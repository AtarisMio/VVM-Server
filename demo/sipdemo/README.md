# 本机 SIP 留言和 MWI 联调

`sipdemo` 通过本机 UDP 传递 SIP 信令和 RTP 音频。它模拟了分机无人接听后进入语音信箱的阶段。整个会话保留在本机，不注册真实话机或对外拨号。SIP 用于录制留言和通知计数，音频与转写由上层 VVM 服务存取。

在 `demo/` 目录运行以下命令，即可在临时端口建立一次完整的来电、录音和 MWI 订阅。测试无需启动主程序。

```sh
go test -race -count=1 -v -run '^TestCallAndMWI$' ./sipdemo
go test -race -count=1 -v ./sipdemo
```

## 接入第三方本机主叫

1. 启动上层程序，记下它输出的 SIP 地址。用同一台机器的 UDP 客户端呼叫 `sip:6002@127.0.0.1:<SIP端口>`。可用信箱为 6001、6002 和 6003。主叫用户名为 1 至 24 位数字。每个信箱同时只接一路，其他来电会收到 486。
2. 用标准完整头名发送 INVITE，包含 Via、From（带 tag）、To、Call-ID、CSeq、Contact、Content-Type 和 Content-Length。采用 CRLF 换行，按正文实际字节数填长度。媒体端口使用本机已绑定的 UDP 端口。下方给出 SDP 样例，替换其中的 42000。
3. 收到 180 后等待约 1 秒，收到带 SDP 的 200 OK 后在 3 秒内发 ACK。沿用信令源端口、Call-ID、From、INVITE 的 CSeq 序号和响应中带 tag 的 To。应答前可发送 CANCEL。
4. 接收 24 个 20 ms RTP 包。服务器播放两个短音、短暂停顿和 1 kHz 提示音。提示音结束后，从 SDP 声明的端口发往应答 SDP 指定的端口。使用 RTP v2、PT 0、G.711 μ-law、单声道 8 kHz，每包建议 160 个采样。使用固定 SSRC、递增序号和时间戳，无 CSRC、扩展头和填充。
5. 最后一个音频包发出后留约 40 ms 再发送 BYE，递增 CSeq。服务端把非空录音交给存储回调，成功返回 200，存储失败返回 500。空录音只结束通话。最多保留 60 秒音频，ACK 后满 65 秒自动结束并提交已有非空录音。

```sdp
v=0
o=- 1 1 IN IP4 127.0.0.1
s=VVM
c=IN IP4 127.0.0.1
t=0 0
m=audio 42000 RTP/AVP 0
a=rtpmap:0 PCMU/8000
a=sendrecv
```

Go 主叫可直接参考 [client.go](client.go) 的 `Call(ctx, addr, box, caller, pcm)`，输入为有符号 16 位、8 kHz 单声道 PCM。它会等待回铃、应答、双向 RTP 和 BYE 回复。该同步写入约定仅用于本演示。

## 订阅消息等待指示 MWI

从同一台主机向信箱 URI 发 SUBSCRIBE，From 用户名与目标信箱一致，带 tag。Contact 须为 `<sip:6002@127.0.0.1:实际信令源端口>`。携带 `Event: message-summary` 和 `Expires: 300`。服务端回复 200 后立刻发初始 NOTIFY。上层程序调用 `Server.Notify(box, unread, read)` 更新计数，计数变化时对应分机的所有有效订阅都会收到 NOTIFY。接收方对每个 NOTIFY 返回 200。

以下为有一条未读、两条已读时的 `application/simple-message-summary` 正文示例，假设服务端 SIP 端口为 41000。

```text
Messages-Waiting: yes
Message-Account: sip:6002@127.0.0.1:41000
Voice-Message: 1/2 (0/0)
```

[probe.py](probe.py) 使用 Python 3 标准库，可从 `demo/` 导入。如下例所示，将端口改为本次服务的实际值，计数改为信箱的预期状态。`expect` 会校验对话、CSeq、订阅状态、正文和未读标记，并回复 200。每次接收超时 4 秒。结束时用原对话发送 `Expires: 0` 并确认终止通知。

```python
from sipdemo.probe import Probe

p = Probe("127.0.0.1:41000", "6002")
try:
    p.expect(0, 0)  # 初始为空
    # 在此调用上层演示接口，向 6002 存入一条留言
    # p.expect(1, 0)
    # 在上层标为已读后执行 p.expect(0, 1)
finally:
    p.close()
```

## 边界

只允许 IPv4 回环地址 127.0.0.1。最多 32 个订阅，最长有效期 300 秒。未实现身份认证、TLS、SRTP、NAT 穿透、完整事务重传或真实 PBX 的振铃决策。任何本机进程都可能模拟主叫或订阅者，联调请仅使用合成数据，不要转发端口或接入真实信箱。MWI 只传状态和计数。此模块自身不包含 GSMA TS.46 的客户端配置、留言下载或转写服务。
