# VVM Server

独立的可视语音信箱参考实现。SIP 电话系统将未接来电转入录音入口，服务端收录 RTP 语音。客户端通过 IMAPS 取回录音和可选文字，跨设备同步已听状态。SIP MWI 可提示未听数量，错过通知时仍能主动取件。

**给 Yak Phone 开发者**　先看[需求短版](docs/00-Yak-request.md)和[客户端接口与验收](docs/02-Yak-client.md)。[10 页对接说明（PDF）](Yak-VVM.pdf)汇总了各方的职责和联调步骤，另有[离线 HTML](Yak-VVM.html)。

> 本仓库是仅限本机的协议演示。IMAPS 和 HTTPS 使用双向 TLS。SIP/UDP 和 RTP 仅在回环地址运行，未加密、未认证。请只使用合成数据，不要将端口转发至公网。服务退出时清空内存信箱。

## 对接文档

| 读者 | 材料 | 重点 |
|---|---|---|
| 产品与架构 | [01 整体架构](docs/01-architecture.md) | 上游电话系统、信箱服务与客户端的边界 |
| Yak 客户端与测试 | [02 客户端接口和验收](docs/02-Yak-client.md) | IMAP 命令、MIME、可选 MWI、Y01–Y07 |
| 服务端与协议负责人 | [03 服务端实现核验](docs/03-implementation.md) | 规范条款、源码位置、测试证据与差异 |
| PBX 集成方 | [04 SIP 录音接入](docs/04-SIP-deposit.md) | 转接、媒体、信箱归属、Asterisk 实验与排障 |

协议范围见 [GSMA TS.46 对照表](docs/TS46-matrix.md)。当前实现了语音取件等功能的子集。SMTP、运营商开通、真实语音识别、移动平台推送和持久化仍在[产品规划](PRD.md)中。另可下载[完整 PRD（PDF）](PRD.pdf)和[离线 HTML](PRD.html)。

## 快速体验

本机需安装 Go 1.24 或更高版本，无第三方 Go 模块依赖。从仓库根目录执行以下命令。

```sh
cd demo
go run .
```

打开终端给出的本机地址。选择 6002，点击「模拟 SIP 来电」，待留言出现后播放、标记或下载。macOS 也可运行根目录的「启动演示.command」。按 Ctrl+C 结束。

![本机合成来电在信箱 B 中显示的录音、示例文字与投递事件](docs/demo.png)

## 复现验证

以下命令均从仓库根目录运行。可先用 Python 3.9+ 标准库解析[两封离线 EML 样本](examples/yak/README.md)，它们的主叫和 UID 相同，所属信箱不同。协议测试另需 Go、支持 TLS 1.3 的 Python 和 macOS 或 Linux 的 `/dev/fd`。

```sh
python3 -B examples/yak/samples.py
python3 -B examples/yak/samples.py --live
(cd demo && python3 -B verify.py)
(cd demo && go vet ./... && go test -race -count=1 ./...)
```

可选的 [Asterisk 录音实验](examples/asterisk/README.md)需要本机 Docker。构建阶段会下载依赖，测试在禁用外部网络的容器内运行。它模拟分机无人接听，检查转接、录音、MWI 计数和 IMAPS 取件。

```sh
sh examples/asterisk/run.sh
```

完整步骤、权限边界和演示 API 见[服务运行说明](demo/README.md)。上述验证使用参考客户端，尚未验证 Yak 真机和生产中继。
