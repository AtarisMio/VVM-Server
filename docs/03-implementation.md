# Yak Phone 可视语音信箱 · 实现核验与联调边界

**建议先联调一条完整路径。** Yak 按 SIP 账户绑定信箱，用独立的 IMAPS 连接查询信箱，按需取得录音和可选文字。播放器真正开始播放时才回写已听。在支持 MWI 的环境中可以另订阅留言计数。入箱由服务端完成，持久化和通知重试仍待实现。

本次核验对象为随包的 [Go 演示程序](../demo/main.go#L40) 与 [Python 测试客户端](../demo/verify.py#L181)。三组信箱、两台共享同一信箱的终端均为测试身份。所有服务仅监听 IPv4 回环地址，**未验证 Yak 真机、移动网络、后台唤醒或生产电话系统**。手机上的 `127.0.0.1` 指向手机自身。请先在同一台开发机联调，不要把本机监听端口直接转发出去。

## 1. 版本与证据范围

- [GSMA TS.46 v2.0，2020-03-18，第 5、7–8 页](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=5) 是此次逐条核对的版本。§1.4 规定了完整符合性要求。本包演示部分协议行为，不作 TS.46 符合性声明。13 节的必选、可选、条件项和产品验收场景见 [表 3 对照](./TS46-matrix.md)。
- [GSMA TS.46 v3.0 发布页，2025-01-28](https://www.gsma.com/get-involved/working-groups/gsma_resources/ts-46-visual-voicemail-interface-specification/) 可确认版本及功能范围。冻结接口前还要根据正式全文和目标厂商的实现说明复核注册、认证、令牌验证与推送要求。下文 TS.46 条款号均指 v2.0。
- [程序入口 `run`](../demo/main.go#L40) 使用同一个内存存储对接 SIP、IMAPS 与 HTTPS。SIP 负责录制来电和通知，IMAPS 负责取件和状态，HTTPS 为本项目辅助接口。每节的代码链接指向当前包具体实现，测试链接标明已覆盖的行为。待补工作属于产品建议。

## 2. SIP 来电怎样变成留言

**已实现。** 对照 [RFC 3261 §§12–15](https://www.rfc-editor.org/rfc/rfc3261.html#section-12)，[`Call`](../demo/sipdemo/client.go#L16) 在 UDP 上发起 INVITE。[`Server.invite` 与 `Server.handle`](../demo/sipdemo/server.go#L140) 返回 180，约 1 秒后返回带 SDP 的 200，等待 ACK 最长 3 秒。振铃中 CANCEL 可终止呼叫。收到 BYE 后向 [`store.ingest` 与 `store.deposit`](../demo/store.go#L144) 提交录音。空录音跳过，非空录音写入失败时演示程序向 BYE 返回 500。该约定只服务于本地测试，Yak 不应依据 BYE 响应认定已有留言。

**差异和分工。** [`parse` 与 `packet.box`](../demo/sipdemo/wire.go#L45) 按请求 URI 的数字用户选择三个测试信箱之一。每个信箱限一路，同时占用返回 486。当前程序没有 REGISTER、分机寻址、来电转接、多设备抢接、完整事务重传及信令认证。服务端需对接实际呼叫控制，锁定原被叫信箱，对最后一台设备离线、无人接听、忙线和用户拒接分别执行配置策略。若已有设备接听，应取消转信箱任务。Yak 无需承担无人接听后的录音工作。

**验证证据。** [`TestCallAndMWI`](../demo/sipdemo/sip_test.go#L12) 核验主叫、信箱与录音回调。[`TestTwoSimultaneousLinesAndDepositFailure`](../demo/sipdemo/sip_test.go#L100) 覆盖两路并发、同信箱忙和存储错误。该测试使用替身存储，实际入箱还受录音长度及容量约束。

## 3. SDP、RTP 和客户端音频格式

**已实现。** [`mediaAddr` 与 `sdp`](../demo/sipdemo/wire.go#L104) 接受单个 `m=audio`，要求 `RTP/AVP` 包含 PT 0，返回 PCMU/8000。两个媒体段、仅 PT 8 或错误的 PT 0 映射均被拒绝。依据 [RFC 8866 §5](https://www.rfc-editor.org/rfc/rfc8866.html#section-5)、[RFC 3550 §5.1](https://www.rfc-editor.org/rfc/rfc3550.html#section-5.1) 和 [RFC 3551 §§4.5.14、6](https://www.rfc-editor.org/rfc/rfc3551.html#section-4.5.14)，[`rtpSender.send` 和 `rtpReader.accept`](../demo/sipdemo/audio.go#L52) 使用 RTP v2、单声道 8 kHz μ-law，发送端通常每 20 ms 发 160 个采样。录音端核对协商端口、SSRC 和序列号，允许序号回绕，丢弃重复及迟到包。

[`Server.handle`](../demo/sipdemo/server.go#L181) 先播放 24 帧提示音，再收录最多 60 秒音频。ACK 后 65 秒结束会话。[`store.deposit`](../demo/store.go#L154) 仅接收至少 800 个采样的录音，每个测试信箱上限 24 条。测试环境不处理 RTCP、抖动缓冲、丢包补偿、NAT、SIP TLS 或 [SRTP](https://www.rfc-editor.org/rfc/rfc3711.html)。外网接入前，服务端应补齐信令与媒体保护、网络适配和弱网录音测试。

**对 Yak 的影响。** 播放已存留言无需加入 RTP 会话。IMAP 录音附件为 μ-law WAVE，HTTPS 播放文件为 PCM16 WAVE。两者都应按容器格式读取。测试依据为 [`TestWireBounds`](../demo/sipdemo/sip_test.go#L149) 的错误 SDP、编码向量及 RTP 边界，以及 [`compare_audio`](../demo/verify.py#L136) 的逐采样比对。

## 4. SIP MWI 只触发信箱刷新

按 [RFC 3842](https://www.rfc-editor.org/rfc/rfc3842.html) 和 [RFC 6665](https://www.rfc-editor.org/rfc/rfc6665.html) 的事件订阅模型，[`Server.subscribe`](../demo/sipdemo/mwi.go#L19) 处理 `Event: message-summary`。本机要求 From 用户等于目标信箱，Contact 与实际 UDP 来源一致，有效期最多 300 秒。200 后立即发送初始 NOTIFY，`Expires: 0` 用于取消。详细报文见 [本机接入说明](../demo/sipdemo/README.md)。

[`store.changed`](../demo/store.go#L127) 排除标删留言，统计未听和已听。[`Server.Notify` 与 `notifyLocked`](../demo/sipdemo/mwi.go#L80) 对计数变化发送 `application/simple-message-summary`，附 `Message-Account`。演示把 `Voice-Message` 的新、旧数量映射为未听、已听，紧急计数固定为零。

| 触发 | Messages-Waiting | Voice-Message | Yak 应做的事 |
|---|---|---|---|
| 空信箱首次订阅 | no | 0/0 (0/0) | 获取初始列表 |
| 新录音入箱 | yes | 1/0 (0/0) | 刷新对应账号并显示未听角标 |
| 另一台设备播放 | no | 0/1 (0/0) | 清角标，保留已听记录 |
| 最后一条删除 | no | 0/0 (0/0) | 同步列表，清理本地副本 |

**联调注意。** Yak 对有效 NOTIFY 回 200，按订阅对话和账户映射定位信箱。不要用默认 SIP 账户归档，不能将 `Messages-Waiting: no` 解释为列表为空。计数相同可能仍有留言替换，前台恢复、网络切换和手动刷新都要重新对账。当前实现不跟踪 NOTIFY 回执或重传，服务端须补订阅鉴权、到期处理、重传和断线恢复。测试见 [`Probe.expect` 与 `Probe.close`](../demo/sipdemo/probe.py#L14) 和 [`verify`](../demo/verify.py#L181)。

## 5. IMAPS 取件和状态同步

[TS.46 §2.1 表 4](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=9) 采用 [IMAP4rev1，RFC 3501](https://www.rfc-editor.org/rfc/rfc3501.html)。演示仅提供该版本的命令子集。`CAPABILITY` 返回 `IMAP4rev1`，没有实现完整 rev1 命令集，也没有宣告 [IMAP4rev2，RFC 9051](https://www.rfc-editor.org/rfc/rfc9051.html)。建议给 Yak 的 IMAP 库配置一条明确的兼容路径，关闭自动探测不支持的扩展。

| Yak 操作 | 目前可用的命令及注意事项 | 实现与测试 |
|---|---|---|
| 建连 | 从第一个字节开始 TLS。客户端证书通过后仍需 `LOGIN`，仅支持 atom 或引号字符串。连续失败 3 次断开，不支持 STARTTLS 或 SASL。 | [`session.run`](../demo/imapdemo/server.go#L130)、[`TestClientCertificateBindsMailbox`](../demo/imapdemo/server_test.go#L200) |
| 选择信箱 | `LIST` 只返回 INBOX。`SELECT INBOX` 可写，`EXAMINE INBOX` 只读。记录 UIDVALIDITY，RECENT 固定为 0，无 UIDNEXT。 | [`session.command`](../demo/imapdemo/server.go#L207)、[`TestPythonIMAPLib`](../demo/imapdemo/server_test.go#L144) |
| 发现现有留言 | `UID SEARCH UNDELETED` 可直接排除标删记录。也接受 ALL、SEEN、UNSEEN、DELETED 四种单独条件。ALL 与 UNSEEN 都可能包含标删记录，不支持组合搜索。 | [`session.command`](../demo/imapdemo/server.go#L207)、[`store.List`](../demo/store.go#L109) |
| 列表与预取 | `UID FETCH 42 (UID FLAGS INTERNALDATE RFC822.SIZE)` 先取标志、收件时间和大小。要显示主叫和时长仍须取整封，使用 `UID FETCH 42 (UID FLAGS BODY.PEEK[])`。响应中的字段名是 `BODY[]`，按 `{N}` 精确读取 N 字节。 | [`session.transfer`](../demo/imapdemo/server.go#L384)、[`inspect_mime`](../demo/verify.py#L155) |
| 已听与撤销 | 播放开始后 `UID STORE 42 +FLAGS.SILENT (\Seen)`。标回未听用 `-FLAGS.SILENT`。用 `UID FETCH 42 (UID FLAGS)` 核对，目标 UID 已消失时可能收到成功状态却没有对应数据。 | [`session.prepare`](../demo/imapdemo/server.go#L467)、[`verify`](../demo/verify.py#L181) |
| 标删与退出 | 以 `+FLAGS.SILENT (\Deleted)` 标删，以 `-FLAGS.SILENT (\Deleted)` 撤销。读写状态的 `CLOSE` 或 `EXPUNGE` 会清除**整个信箱**中所有标删记录。没有按 UID 清除的命令。只想断开时用 `LOGOUT`。 | [`session.command`](../demo/imapdemo/server.go#L207)、[`store.Expunge`](../demo/store.go#L190)、[`TestDelivery`](../demo/store_test.go#L16) |

上表的 42 为示例 UID。请按 **服务实例、账户、信箱、UIDVALIDITY、UID** 建索引，不使用 FETCH 响应开头的消息序号作为长期标识。收到新 UIDVALIDITY 后重新建索引，切勿重放旧的标删和已听操作。[`newStore`](../demo/store.go#L69) 每次启动重新生成 UIDVALIDITY，UID 从 1 开始。服务端需要持久化 UID 分配和信箱代次，处理多设备并发更新与过期写入。

**三个会影响实际体验的差异**

1. [`session.prepare`](../demo/imapdemo/server.go#L467) 在输出正文前写入标志。读写状态下用 `BODY[]` 或 `RFC822` 即使下载中断也可能变成已听。预取、生成波形和点开详情统一使用 `BODY.PEEK[]`。用 `+FLAGS` 或 `-FLAGS` 局部修改，直接 `FLAGS` 会覆盖其他标志。
2. [`session.transfer`](../demo/imapdemo/server.go#L384) 不支持 `BODYSTRUCTURE`、`ENVELOPE`、`BODY.PEEK[HEADER]`、指定 MIME 部件或字节区间。[TS.46 §2.1.1.4](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=11) 已限制按字节区间取件。当前实现连按部件取件也未提供。服务端宜优先增加只取头部和独立音频、文本部件，降低移动端列表开销。
3. [`session.command`](../demo/imapdemo/server.go#L207) 的 `NOOP` 仅回应成功，没有 IDLE、STATUS 或主动跨会话更新。当前会话空闲 90 秒后断开。Yak 重新连接后应重新 SELECT、查询可见 UID 并核对 FLAGS。服务端还需补齐所选标准配置中的 QUOTA、METADATA、认证与错误响应。更多限制见 [IMAPS 清单](../demo/imapdemo/README.md)。

## 6. MIME 录音、文字与原始时间

参照 [TS.46 §§2.1.3、2.1.5](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=16)、[RFC 2045](https://www.rfc-editor.org/rfc/rfc2045.html)、[RFC 2046](https://www.rfc-editor.org/rfc/rfc2046.html) 及 [RFC 3458](https://www.rfc-editor.org/rfc/rfc3458.html)，[`envelope`](../demo/media.go#L61) 生成 `multipart/mixed`。Yak 解析时按字段语义和媒体类型定位部件，避免依赖固定附件顺序。

| 字段或部件 | 当前实现及 Yak 展示方式 |
|---|---|
| `Message-Context: voice-message`、From、To | 依 Message-Context 识别语音，主叫从 From 解析。当前只生成数字主叫。正式客户端需处理隐藏号码，不能依据 Subject 或主叫把留言放到另一个 SIP 账户。 |
| Date、INTERNALDATE、`received_at` | 标准中的 Date 表示发送时间，INTERNALDATE 为信箱内部日期。演示均来自 [`store.deposit`](../demo/store.go#L154) 的同一 UTC 入箱时刻，精度为秒。按用户时区展示原始时间，离线补拉不改成下载时间。 |
| `Content-Duration` 与 `duration_ms` | 前者按秒向上取整，后者为毫秒。播放器进度按实际采样或解码时长计算。 |
| `audio/wav; codec=g711u` | Base64 解码后为 WAVE 格式 7、单声道、8 kHz。按 RIFF 数据块解析，不能假定 44 字节固定头。参见 [`wave`](../demo/media.go#L21)。 |
| `text/plain; charset=utf-8` | 可选 Base64 文本。`X-Transcription` 的 `Source-ID` 对应**文本部件自身**的 `Content-ID`。样例带 `X-Demo-Source: fixture`。无文字时仍能听原音。 |

**差异和分工。** [`sample`](../demo/media.go#L124) 与 [`store.ingest`](../demo/store.go#L144) 使用预设的语音脚本或测试音说明，仅当模拟呼叫及录音长度匹配时附带文本。没有真实语音识别、§2.5 的按需或自动转写命令，也没有异步替换。若后续用新 UID 替换旧邮件，服务端可按 [§2.1.5.1](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=20) 写入 `X-Original-Msg-UID`，Yak 在相同信箱和代次内合并，保留已听状态，避免重复提醒。证据见 [`TestDelivery`](../demo/store_test.go#L16)、[`TestPartialFixtureAndEventPrivacy`](../demo/store_test.go#L84) 和 [`inspect_mime`](../demo/verify.py#L155)。

## 7. 双向 TLS 和设备解绑

[`newIdentity`](../demo/identity.go#L31) 生成临时 CA、服务端证书和独立的设备证书。[`run`](../demo/main.go#L40) 将同一套最低 [TLS 1.3](https://www.rfc-editor.org/rfc/rfc8446.html) 的双向验证配置给 HTTPS 和 IMAPS。IMAPS 采用 [RFC 8314 §3.2](https://www.rfc-editor.org/rfc/rfc8314.html#section-3.2) 描述的隐式 TLS 方式。独立复用 [`imapdemo.Start`](../demo/imapdemo/server.go#L52) 时，库只设置最低 TLS 1.2，调用方仍需配置客户端验证和信箱授权。

- [`store.role`、`Allow` 与 `unbind`](../demo/store.go#L88) 对已验证的客户端叶证书做 SHA-256 指纹映射。两个测试设备各自持证，共享同一信箱口令。HTTPS 只校验双向 TLS 和设备权限，IMAP 另校验口令。
- [`app.api`](../demo/app.go#L40) 接受 `DELETE /api/device` 解绑当前测试身份。撤权后新的 HTTPS 请求返回 403，已有 IMAP 会话的后续取件返回 NO，另一台设备仍能使用。撤权表保存在本次进程内，未实现 CA 级吊销。SIP 与 MWI 尚未关联该设备身份。
- 服务端要补充设备签发、续期、丢失撤权、持久化绑定及多账户权限。Yak 需分别管理 SIP 身份、VVM 设备证书和 IMAP 凭据。解绑后停止重试、清除该设备对应授权和缓存。测试管道 [`writeHarness`](../demo/main.go#L124) 仅用于自动化，不作为客户端开通接口。

验证见 [`TestHTTPBoundary`](../demo/app_test.go#L12)、[`TestScope`](../demo/store_test.go#L66) 与 [`verify`](../demo/verify.py#L181)。这些测试覆盖无证书、越权、错误密码及已有会话解绑，未覆盖过期续签和线上发证。

## 8. HTTPS 辅助接口与 Web 参考行为

[`app.api` 与 `app.message`](../demo/app.go#L40) 实现本地信箱 API。它与 TS.46 §2.10 的 Push 注册服务用途不同。下表用 `B` 表示 `/api/boxes/{box}`，`M` 表示 `B/messages/{uid}`。所有写请求携带 `X-VVM-Demo: 1`，这是演示程序的额外请求头。

| 操作 | 返回及副作用 |
|---|---|
| `GET /api/state`、`GET B/messages`、`GET M` | 分别返回授权范围内的状态与事件、指定信箱列表、单条元数据。HTTP 数据没有 UIDVALIDITY，不能单凭 UID 跨服务重启复用缓存。 |
| `GET M/audio`、`GET M/mime` | 返回 PCM16 WAV 和完整 EML，下载不改已听。支持 [HTTP Range](https://www.rfc-editor.org/rfc/rfc9110.html#section-14)。[`verify`](../demo/verify.py#L181) 比对 EML 和 IMAP 原件。 |
| `PUT M` | 请求体 `{"seen":true}` 或 `{"seen":false}`。只更新已听状态。网页参见 [`audio.onplaying`](../demo/web/app.js#L294) 及 [`change`](../demo/web/app.js#L204)。 |
| `DELETE M` | 立即永久删除单条并返回 204。IMAP 标删的留言在 HTTP 下已不可见，撤销标删后可再次出现。两种删除语义不可直接互换。 |
| `POST B/demo` | [`app.call`](../demo/app.go#L136) 触发一次本机模拟呼叫，成功 201，繁忙或满箱 409。仅用于测试，不应加入 Yak 正式客户端。 |

[`console`](../demo/app.go#L165) 通过 HTTP 向本机浏览器提供页面，内部代理用具备全部演示信箱权限的证书连接 HTTPS。[`poll`](../demo/web/app.js#L306) 每轮刷新结束约两秒再查一次。Yak 如需直接使用 HTTPS，请与服务端另行明确版本、分页、稳定标识、条件写入和删除恢复，避免依赖控制台 Cookie 或管理权限。

## 9. Push、开通与剩余服务端工作

| 规范范围 | 当前证据和差异 | 服务端待交付及 Yak 处理 |
|---|---|---|
| [§§2.7–2.8 开通及短信](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=35)、[§2.13 认证](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=64) | [`newStore`](../demo/store.go#L69) 直接创建测试信箱。没有运营商状态机、激活、停用、STATUS 短信或 OTP 加凭据推送。 | 选择标准开通路径并验证账户归属。自建 mTLS 方案应单独标明。Yak 分开呈现信箱未开通、设备失效、暂时离线和信箱为空。 |
| [§§2.10–2.12 注册、通知与令牌验证](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=56) | [`store.deposit`](../demo/store.go#L154) 只写本地 NEW_MESSAGE 与脱敏 SYNC 示例。没有发送短信或系统推送，未实现设备令牌上报、加密投递或重试。 | 需实现多设备和多账号绑定、令牌更新、验证、解绑、按设备加密与失败重试。Yak 以推送触发授权信箱同步，保留漏推恢复路径。§2.8 在未实现 Push 时要求短信触发，MWI 不能代替该要求。 |
| [§2.2 客户端投递](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=21)、[§2.9 消息类型](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=56) | [`store.ingest`](../demo/store.go#L144) 只接受本机录音，缺少 SMTP 提交、转发和回执。MIME 只验证语音及可选文字。 | 标准投递、其他消息类型和错误回执需另行开发互测。首轮 Yak 联调聚焦收听。 |
| [§§2.3–2.6 自助设置、引导、转写和问候语](./TS46-matrix.md) | [`session.command`](../demo/imapdemo/server.go#L207) 仅支持 INBOX。[`greeting`](../demo/sipdemo/audio.go#L93) 由代码合成固定提示音。 | 服务端按产品范围提供相应命令及能力声明。未确认服务端支持前，Yak 隐藏问候语上传、自助转写等入口。 |

## 10. 如何验证与判定结果

在 [`demo` 目录](../demo/README.md) 执行以下命令。测试自行启动隔离进程，使用合成录音和临时证书，无需提供个人账号、电话、推送令牌或私钥。

```sh
go vet ./...
go test -race -count=1 -v ./...
python3 -B verify.py
```

本次使用 Go 1.27.3、Python 3.15.2，在 macOS arm64 复核。`go vet` 通过，13 个 Go 测试及 [`verify.py` 的 6 组检查](../demo/verify.py#L181) 通过。另在一次性本机实例上手动复核 UIDVALIDITY、预取与自动标听、标删与撤销、读写 CLOSE 清除，以及音频和 MIME 的 `Range: bytes=0-31` 均返回 206 和 32 字节。后者属于本轮额外检查，不在随包脚本的 6 组检查内。

**尚待双方联调。** 由服务端提供可供设备访问且经过认证的测试环境。用 Yak 两台设备与两个账户，依次验证初次同步、跨设备已听、无文本录音播放、离线期间新增和删除、令牌轮换、撤销单台设备及弱网重连。每一步同时核对账户归属、列表、音频、标志和角标。自动化通过只证明上述本机链路可工作。
