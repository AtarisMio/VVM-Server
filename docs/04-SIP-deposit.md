# 独立 VVM Server 如何接收 SIP 来电并录制留言

一通电话拨给分机 6002，两台终端都没接。电话系统保留主叫通话，向 VVM 的录音入口发起新的 SIP 会话。VVM 播放问候语和提示音，收取主叫方向的媒体，挂机后将录音存入 6002。即使两台终端都离线，录音也能完成。终端恢复连接后从信箱同步留言。

**已验证无人接听转留言。** 在隔离环境中，Asterisk 20.11.1 判断本地模拟终端无人接听，随后经 PJSIP 转到 6002。一次实测录得 1.98 秒合成音，IMAPS 与 HTTPS 取回的音频逐样本匹配。独立订阅者收到了未听计数变化。[复现实验](../examples/asterisk/README.md)没有接入真实电话线路或 Yak 终端。生产中继、终端呼叫分叉和跨网媒体安全需要另行验证。

## 一、生产接入的责任划分

下文第一至三节为产品接入约定。第四节给出可复现的本机实验。SIP 录音入口是本服务选配的适配器，TS.46 的取件和终端开通能力可独立实现。参见[产品边界与投递契约](../PRD.md)及[标准对照表](TS46-matrix.md)。

| 组件 | 负责的工作 | 接口 |
|---|---|---|
| PBX 或呼叫应用服务器 | 认证分机、唤醒设备、并行响铃、决定何时转留言，确保只有一条通话获胜 | 至终端的呼叫与至 VVM 的投递各有独立对话 |
| VVM SIP 适配器 | 验证中继，解析目标，协商媒体，播放问候，录制和提交音频 | 接收 INVITE 和主叫媒体，调用内部投递接口 |
| 信箱核心 | 为每条留言分配身份，保存音频、时间、主叫隐私属性和可选转写，维护计数 | 提交完成后发布事件，提供授权取件及状态变更 |
| Yak 等客户端 | 按当前 SIP 账号绑定信箱，展示未听计数和列表，按需播放、标记或删除 | MWI 获取计数，另经 IMAPS 或约定的 HTTPS API 获取内容 |

### 选择转接条件

电话系统应在入呼时确定租户和目标分机，保存这次入呼的唯一标识。全部设备共享一次转接决策。例如给终端留出 20 秒接听窗口，具体时长由运营者配置。若平台支持移动唤醒，先完成唤醒和等待注册，再判断联系结果。只看到当前注册数为零，无法判定本次呼叫已经失败。

| 情况 | 建议处理 |
|---|---|
| 任一设备已接听 | 桥接获胜分支并撤销其他分支，不再创建留言 |
| 全部终端超时，或唤醒窗口结束后确认无人可达 | 按该信箱的无人接听或不可达策略转入一次 |
| 一台设备忙，其他设备仍响铃 | 等待其他分支，全部忙时再按忙转策略处理。单独配置拒接、勿扰行为 |
| 主叫取消、号码未分配、路由错误、认证失败 | 停止本次尝试，路由或认证错误进入告警，不兜底到其他信箱 |
| VVM 不可用、无容量或无可用媒体 | 回到 PBX 的失败处理，给出提示或结束。禁止把失败呼叫转回同一入口 |

Asterisk 可用 [PJSIP_DIAL_CONTACTS](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/Dialplan_Functions/PJSIP_DIAL_CONTACTS/) 获取同一地址记录的所有联系人。执行 [Dial](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/Dialplan_Applications/Dial/) 后，结合 `DIALSTATUS` 和各分支的最终结果执行策略。`CHANUNAVAIL` 也可能表示目标配置错误，`BUSY` 也可能来自勿扰模式。不要将全部失败状态统一解释成无人接听。

### 绑定中继、租户和信箱

给投递入口分配独立的服务域名及中继身份。生产建议使用双向 TLS 校验对端和服务名，按认证结果限定可访问的租户与目标地址。中继只获准投递，终端订阅、取件、删除和拨号收听分别鉴权。见 [RFC 5922](https://www.rfc-editor.org/rfc/rfc5922.html)。

| 输入 | 解析约定 |
|---|---|
| 对端身份及租户 | 以已验证中继和预置域名映射租户。不同租户可有相同分机号 |
| Request-URI | 简单模式使用 `sips:6002@deposit.example.net`，按中继、租户、目标域和用户部分精确映射信箱。与普通分机注册域分离，避免路由循环 |
| 转接对象和原因 | 如双方约定共享入口，可采用 [RFC 4458](https://www.rfc-editor.org/rfc/rfc4458.html#section-6) 的 `target`、`cause` 参数，例如 `sips:voicemail@deposit.example.net;target=sip:6002%40phones.example.net;cause=486`。这里 486 表示忙，内层 URI 中的 @ 必须转义 |
| 多级转接 | 双方约定选用原被叫还是最后转接者。可按 [RFC 7044](https://www.rfc-editor.org/rfc/rfc7044.html) 解析受信的 History-Info。禁止直接信任终端自行填入的转接头。目标有歧义时拒绝投递 |
| From、P-Asserted-Identity、Privacy | 仅从可信域获取已核实主叫身份。受限来电按匿名展示，隐藏号码不进入日志、通知和转写。参见 [RFC 3325](https://www.rfc-editor.org/rfc/rfc3325.html)。主叫字段不能授权访问信箱 |
| Call-ID、双方 tag、CSeq、Via branch | 跟踪对话、排序和去重。另由上游或适配器建立稳定的投递标识，覆盖重试时 Call-ID 改变的情况 |

运维侧应维护一份明确映射，例如“中继 A / 租户甲 / 6002 → 信箱 B，账号甲的 6002 可取件”。客户端绑定应包含账户和服务域，避免将另一个域下同名分机的计数、音频放入当前账号。示例中的 6002 仅是合成数据。

## 二、从 INVITE 到留言入箱

### 通话与录制时序

```text
主叫              PBX                 终端组             VVM 适配器       信箱核心
 │──呼入──────────►│──并行呼叫──────────►│                    │              │
 │                 │◄──超时或全部忙─────│                    │              │
 │                 │──INVITE + SDP，目标 6002───────────────►│              │
 │                 │◄─可选 180，随后 200 OK + SDP────────────│              │
 │                 │──ACK───────────────────────────────────►│              │
 │◄──问候语与提示音─│◄──────────受保护的下行媒体──────────────│              │
 │──提示音后留言───►│───────────受保护的主叫媒体─────────────►│              │
 │──挂机──────────►│──BYE───────────────────────────────────►│              │
 │                 │◄─200 OK─────────────────────────────────│              │
 │                 │                                         │──提交录音───►│
 │                 │                                         │              │──发布变更
```

1. 接听前校验中继、路由、可用配额、媒体和存储健康。建议对不支持的媒体返回 488，暂时不可用返回 503。未知或未授权目标按统一策略拒绝，避免暴露信箱清单。
2. INVITE 携带 SDP offer，200 OK 给出 answer。ACK 后播放问候、录音告知和提示音。确认主叫能听到提示且上行能送到录音端。媒体协商见 [RFC 3264](https://www.rfc-editor.org/rfc/rfc3264.html)。
3. 仅采集提示音结束后的主叫方向。按 RTP 序号排重、按时间戳处理乱序和丢包。G.711 PCMU 在 RTP/AVP 中使用 PT 0、8 kHz、单声道，20 ms 一包时为 160 个样本。若主叫侧只有另一种编码，PBX 需锚定媒体并完成转码。参见 [RFC 3550](https://www.rfc-editor.org/rfc/rfc3550.html) 和 [RFC 3551](https://www.rfc-editor.org/rfc/rfc3551.html#section-6)。
4. 生产中继独立协商 [SRTP](https://www.rfc-editor.org/rfc/rfc3711.html)，限制协商地址和媒体端口。使用 [SDES](https://www.rfc-editor.org/rfc/rfc4568.html) 时保护承载密钥的 SDP，禁止记录完整报文。SIP 的 TLS 无法替代媒体加密。任一侧不支持约定的加密方式时拒绝降级。
5. 主叫挂机、主动结束、静音或时长达到阈值时结束录制。支持按键结束需另协商 [RFC 4733](https://www.rfc-editor.org/rfc/rfc4733.html) 的 telephone-event。保存有效片段，丢弃空录音，断线中断要有标志。产品建议上限 120 秒，具体规则见产品需求第 05 节。

### 处理取消、重传和提交失败

- **接听前收到有效 CANCEL 时**，应回应 CANCEL 并结束待决 INVITE，通常返回 487。若 200 OK 与 CANCEL 交叉，上游仍须 ACK 已接通对话，再用 BYE 清理未选中的分支，丢弃该分支录音。见 [RFC 3261 §9](https://www.rfc-editor.org/rfc/rfc3261.html#section-9) 与 [§13.2.2.4](https://www.rfc-editor.org/rfc/rfc3261.html#section-13.2.2.4)。
- **通话结束时**，对话内有效 BYE 按 [RFC 3261 §15.1.2](https://www.rfc-editor.org/rfc/rfc3261.html#section-15.1.2) 返回 2xx。该响应只确认通话结束。录音是否成功入箱应查询投递状态。
- **提交留言前**，用租户、信箱和投递标识做幂等检查。保存媒体引用、校验摘要、原始时间、时长、主叫隐私属性和结束原因。录音、索引及待发事件提交后，返回稳定留言 ID 和 UID。重试只复用既有结果。异步转写失败不影响原音可播放性。

## 三、把通知送到正确的 SIP 账户

录音中继只处理通话。每个账号还需选择一个 MWI 通知来源，并配置独立的取件地址与授权。以下两条路径按账号二选一，避免同一账户收到两套互相覆盖的计数。

### 路径 A　终端直接订阅 VVM

适用于客户端能单独指定 MWI 服务地址、资源 URI 和订阅身份的场景。终端向已授权信箱发 `SUBSCRIBE`，携带 `Event: message-summary`、可接收通知的 Contact、Expires 和 `Accept: application/simple-message-summary`。订阅成功后接收初始 NOTIFY，此后接收完整计数。终端对每个有效 NOTIFY 回 200，按实际有效期续订，重连后重新取全量状态。注意首个 NOTIFY 可能早于 SUBSCRIBE 的最终响应到达。见 [RFC 6665](https://www.rfc-editor.org/rfc/rfc6665.html) 及 [RFC 3842](https://www.rfc-editor.org/rfc/rfc3842.html)。

以下正文表示 6002 有一条未听和两条已听的语音留言，紧急留言数均为零。

```text
Messages-Waiting: yes
Message-Account: sip:6002@phones.example.net
Voice-Message: 1/2 (0/0)
```

### 路径 B　由 PBX 向终端发送 MWI

若客户端只向 SIP 注册服务订阅，或 VVM 入口仅允许上游中继连接，建议选择此路径。VVM 负责生成计数，PBX 负责对账号授权和投递。以 Asterisk 为例，以下为生产适配方案。随包演示仅验证了路径 A。

1. 在隔离的 PBX 实例核实外部 MWI 提供者及 `res_mwi_external_ami` 可用，确认与已有本地语音信箱模块的兼容性。按“租户 + 信箱”分配唯一外部邮箱名。
2. 由受限的服务端适配器在受保护的管理连接上调用 [AMI MWIUpdate](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/AMI_Actions/MWIUpdate/)，用 `Mailbox` 指定外部邮箱名，`NewMessages` 和 `OldMessages` 分别写入未听与已听总数，归零时两个值都显式发送。重连后重放最新快照，按版本丢弃旧更新。手机无需访问管理接口。
3. 支持 SUBSCRIBE 的终端在 PJSIP **AOR** 的 `mailboxes` 关联上述邮箱。若只接收非订阅式 NOTIFY，在 **endpoint** 上关联。参见 [Asterisk res_pjsip 的 mailboxes 选项](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/Module_Configuration/res_pjsip/)。验证每个账户只收到自己的计数。

### Yak 客户端需要提供的能力

- 账户设置区分 SIP 注册地址、可选的 MWI 资源和 VVM 取件服务。支持直接订阅时，配置独立的信任与凭据。无法指定 MWI 服务时，可对接路径 B。
- 收到 MWI 时按已认证账户和订阅对话归属更新角标。通过 IMAPS 或约定的 HTTPS API 查询列表和下载音频，展示可选转写。MWI 没有录音附件，无法从一条计数推导出具体的留言 UID。
- 启动、切回前台、网络恢复时主动同步。即使两次更新之间未听总数相同，也可能更换了留言。以服务端信箱状态为准，不能只靠计数变化决定是否取件。
- 未实现可视信箱时，产品可提供独立、需鉴权的拨号收听入口，例如内部短号 `*97`。收听路由与录音路由分开，演示代码尚未实现拨号收听。

## 四、同机 Asterisk PJSIP 隔离实验

### 运行条件

实验使用同一网络命名空间中的两个独立进程。Asterisk 向 `127.0.0.1:15070` 发送 SIP 信令，向 SDP 协商的另一个本机端口发送 RTP 测试音。全程不接外线或真实账号，不使用麦克风。两个普通容器各自的 127.0.0.1 互不相通，不能直接照抄为跨容器部署。请在全新隔离环境内运行，不要覆盖现有 PBX 的配置。

随包提供[可运行的 Asterisk 示例](../examples/asterisk/README.md)。从交付包根目录执行以下命令。需要 Go 1.24+、POSIX shell 和本机 Linux Docker 引擎。构建时可能需要下载依赖。运行时禁用容器外部网络，脚本会自行检查录音、取件和 MWI，无需浏览器或以下手动步骤。

```sh
sh examples/asterisk/run.sh
```

若手动复现，先在独立的测试环境内准备 Asterisk 和浏览器，再从 `demo/` 目录启动 VVM，保留终端给出的网页地址。

```sh
go run . -sip-port 15070
```

### 第一步　配置单向投递中继

在独立测试实例使用以下 [pjsip.conf](../examples/asterisk/pjsip.conf)。静态 AOR 给出服务地址，Dial 中的 6002 决定目标用户，全程无需向 VVM 发 REGISTER。`from_user` 固定合成主叫仅用于实验，生产必须保留可信的实际主叫或匿名标记。参数可查 [Asterisk res_pjsip](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/Module_Configuration/res_pjsip/) 和 [PJSIP 拨号方式](https://docs.asterisk.org/Configuration/Channel-Drivers/SIP/Configuring-res_pjsip/Dialing-PJSIP-Channels/)。

```ini
[vvm-udp]
type=transport
protocol=udp
bind=127.0.0.1:15060

[vvm-test]
type=endpoint
transport=vvm-udp
context=reject
disallow=all
allow=ulaw
from_user=71111
timers=no
ice_support=no
direct_media=no
media_address=127.0.0.1
bind_rtp_to_media_address=yes
aors=vvm-test-aor

[vvm-test-aor]
type=aor
contact=sip:127.0.0.1:15070
```

### 第二步　配置超时转接和测试音

以下 [extensions.conf](../examples/asterisk/extensions.conf) 让本机 Local 通道持续响铃，等待 2 秒后只有 `DIALSTATUS=NOANSWER` 才转至 VVM。服务应答后测试主叫再等 1 秒，越过提示音，然后用 [PlayTones](https://docs.asterisk.org/Asterisk_20_Documentation/API_Documentation/Dialplan_Applications/PlayTones/) 发 2 秒 440 Hz 音调。

```ini
[reject]
exten => _X!,1,Hangup()

[vvm-source]
exten => sample,1,Wait(1)
 same => n,PlayTones(440)
 same => n,Wait(2)
 same => n,StopPlayTones()
 same => n,Hangup()

[unanswered]
exten => 6002,1,Ringing()
 same => n,Wait(4)
 same => n,Hangup()

[vvm-ingress]
exten => 6002,1,Dial(Local/6002@unanswered/n,2)
 same => n,GotoIf($["${DIALSTATUS}" = "NOANSWER"]?leave:done)
 same => n(leave),NoOp(VVM-TEST-NOANSWER)
 same => n,Dial(PJSIP/6002@vvm-test,10)
 same => n(done),Hangup()
```

### 第三步　触发一次转接并核对内容

在加载上述配置的独立 Asterisk 实例控制台执行 [channel originate](https://docs.asterisk.org/Operation/Asterisk-Command-Line-Interface/Creating-and-Manipulating-Channels-from-the-CLI/)。先检查目的地址属于本机测试实例。

```text
pjsip show endpoint vvm-test
pjsip show aor vvm-test-aor
dialplan show vvm-ingress
channel originate Local/6002@vvm-ingress/n extension sample@vvm-source
```

1. 上游应从 Local 响铃分支进入 `VVM-TEST-NOANSWER`，随后 VVM 才出现 INVITE。这里第二个 Dial 的 10 秒是等待 VVM 接听的上限，不限制录音时长。观察应答、ACK、RTP 和 BYE，最后检查入箱状态。
2. 在网页的 6002 看到来自 71111 的一条录音。调低播放音量后试听，预期约 2 秒单音。6001 和 6003 保持不变。第三方 SIP 来电没有预设转写。
3. 如需单独定位中继，可另发一次 `channel originate PJSIP/6002@vvm-test extension sample@vvm-source` 跳过响铃。此命令会另建一条测试留言，不验证无人接听策略。

### 第四步　另行验证 MWI

这一步可选。需要验证时，先准备空信箱，**先订阅，再执行第三步的呼叫**。从同一网络命名空间中的 `demo/` 目录运行以下 Python 片段。每一步先在网页或 Asterisk 完成相应动作，再回到终端按回车。探针直接订阅 VVM，PBX 未参与计数投递。

```python
from sipdemo.probe import Probe

p = Probe("127.0.0.1:15070", "6002")
try:
    p.expect(0, 0)
    input("发起一次转接，等 6002 出现未听留言后回车")
    p.expect(1, 0)
    input("在网页播放该留言，等状态变为已读后回车")
    p.expect(0, 1)
    input("在网页删除这一条测试留言后回车")
    p.expect(0, 0)
finally:
    p.close()
```

探针的订阅有效期为 300 秒。网页事件只说明服务端生成了计数，探针收到并确认 NOTIFY 才能证明订阅路径生效。另可执行 `python3 -B verify.py`，它使用自己的临时服务和内置主叫，验证双设备取件与计数，不能代替上面的 Asterisk 转接测试。

## 五、现版限制与排障

### 演示实现与生产系统的差异

| 项目 | 演示行为 | 上线前还需实现或验证 |
|---|---|---|
| 网络与认证 | SIP 和 RTP 仅支持本机 IPv4 回环上的明文 UDP。IMAPS、HTTPS 有独立的双向 TLS。浏览器通过本机代理管理全部测试信箱 | 中继证书、租户 ACL、SRTP、限流、撤权和故障切换。禁止给演示端口做公网转发 |
| 路由 | Request-URI 的用户名只接受 6001、6002、6003。From 需为 1 至 24 位数字。未解析 RFC 4458、History-Info、匿名主叫或中继身份 | 在受信入口转换为明确的目标，不能把所有来电改为固定主叫。无权限或目标歧义时拒绝 |
| 对话 | 每箱同时一路。180 后固定等待约 1 秒，收到 200 后需在 3 秒内 ACK。单个 Via，无代理、REGISTER、完整事务重传或转移能力 | 真正的超时由上游决定。实验里 PBX 等待 2 秒和 VVM 固定等待 1 秒会叠加。生产处理分叉、重传、取消和重启恢复 |
| 媒体 | 一个 `m=audio`，`RTP/AVP 0`，`c=IN IP4 127.0.0.1`。RTP 源端口须等于 SDP 声明值，SSRC 固定、序号递增，不接收带扩展头、CSRC 或填充的包 | 确定媒体锚点，增加受保护的编码协商、抖动缓冲、乱序和中断处理 |
| 录制 | 两段短音、停顿和提示音合计约 480 ms。最多保留 60 秒音频，ACK 后 65 秒触发会话上限。未收到有效音频包时跳过，少于 800 个样本的非空录音在存储层被拒绝。无语音活动检测 | 真实问候、告知、静音与 DTMF 结束，处理有效短留言。仅收到静音包也可能在演示中生成留言 |
| 提交 | 每箱最多 24 条，仅存内存。演示在回调完成后回复 BYE，失败时可能返回 500。进程退出后清空 | 按第二节将 BYE 和业务提交分开，预先检查配额，持久化后才发布通知 |
| 通知 | 直订要求订阅者用户名与信箱相同，Contact 与订阅源端口匹配。最多 32 个订阅，每次最长 300 秒。无真实设备推送或 PBX 管理接口联动 | 订阅鉴权、刷新与退订、每台终端的离线补同步，验证客户端的订阅地址与账户归属 |

### 根据现象定位故障

| 现象 | 先检查 | 通过条件 |
|---|---|---|
| Local 响铃后没有 INVITE | 核对 `DIALSTATUS`、上下文、AOR 及同一网络命名空间 | 只有命中 NOANSWER 分支才发起一通至 6002 的投递 |
| 404、486 或 488 | 分别检查目标和主叫格式、该信箱是否已有录音会话、SDP 地址与 PT 0 | 服务回 200，ACK 到达同一对话 |
| 已应答但无录音 | 对照 SDP 声明与实际 RTP 源端口。确认发送在提示音之后，持续足够时长，检查媒体是否绕开 PBX | 日志出现录音、入箱成功，能读到预期主叫和音调 |
| 计数变化却找不到音频 | 核对账户到信箱映射、取件 ACL 和 UIDVALIDITY。独立验证 IMAP 与 HTTPS | 同一 UID 在两种接口可取，预取不改变未听标志 |
| 已入箱但手机没有提示 | 依次查授权信箱、订阅是否续期、首个 NOTIFY、PBX 是否收到外部计数、设备是否具备后台通知通道 | 终端重新前台时可同步，重订阅恢复正确计数，没有跨账号提醒 |

验收时另外注入真人抢接、主叫提前取消、满箱、相同分机号跨租户、录制中断和重复投递。每次记录脱敏的会话关联号、命中路由、结束原因及提交状态，避免保留完整信令、媒体内容或用户号码。上述异常注入属于上线验收要求。

实现细节可对照 [SIP 报文与 SDP](../demo/sipdemo/wire.go)、[录音状态机](../demo/sipdemo/server.go)、[订阅实现](../demo/sipdemo/mwi.go)、[信箱存储](../demo/store.go)和[端到端校验程序](../demo/verify.py)。
