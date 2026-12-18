# 用 Asterisk 复现一次 SIP 留言

在项目根目录执行下列命令。需要 Go 1.24+、POSIX shell 和本机运行的 Linux Docker 引擎（arm64 或 amd64）。构建阶段可能需要从 Docker Hub 和 Alpine 仓库下载镜像和依赖。测试阶段使用 `--network none`，Asterisk 和 VVM 在同一容器内共享回环接口，不映射任何主机端口。

```sh
sh examples/asterisk/run.sh
sh examples/asterisk/run.sh direct
```

第一条命令测试无人接听转留言。第二条是可选的直达信箱测试，便于区分拨号计划问题与录音问题。脚本每次都创建空信箱，不依赖已经打开的浏览器演示，不需要真实话机或密码。示例配置只能用于隔离实验，不可覆盖现有 PBX 配置。

## 实际链路

1. [run.sh](run.sh) 在宿主交叉编译 [Go 服务](../../demo/main.go)，将测试所需文件只读挂载到临时容器。[inside.sh](inside.sh) 在容器内启动 Asterisk 并检查 PJSIP 端点。
2. [extensions.conf](extensions.conf) 在默认模式先向本机 Local 通道发起模拟分机呼叫。该通道仅响铃。2 秒后 Asterisk 确认 `DIALSTATUS=NOANSWER`，才执行 `Dial(PJSIP/6002@vvm-test,10)`。直达模式跳过最初的响铃判断。这里的 10 是等待信箱应答的秒数。
3. [pjsip.conf](pjsip.conf) 让 Asterisk 从 127.0.0.1:15060 向 127.0.0.1:15070 发送 SIP INVITE。目标 URI 的用户为 6002，测试主叫固定为 71111。媒体采用 PCMU，RTP 也只走回环。应答后测试端等待 1 秒避开提示音，发送约 2 秒的 440 Hz 合成音再挂机。
4. [test.py](test.py) 通过 mTLS 登录 IMAPS，预取并解析唯一一封留言，检查主被叫、G.711 μ-law WAV、音频时长和频率，并与 HTTPS PCM 逐样本比对。外部 SIP 来电只含录音，没有预设文字。另用独立的 [MWI 探针](../../demo/sipdemo/probe.py) 检查计数变化。探针直接向 VVM 订阅，未测试 PBX 代理 MWI。
5. 预取应保持未听。脚本写入已听标志并再次核对计数，最后退出。用于 IMAPS 和 HTTPS 的测试身份经匿名管道传递。运行结束删除临时容器、测试目录和专用镜像，Docker 本地构建缓存可能保留。

## 实测范围

Asterisk 20.11.1、Alpine 3.22、Linux arm64 下，一轮无人接听测试结果如下。受 RTP 发送和挂断时序影响，各轮样本数可能略有变化。

```text
PASS  71111 -> 6002, 15840 samples, 1.980 s, 872 rising zero crossings, IMAPS G.711 matches HTTPS PCM
PASS  mTLS, UID FETCH BODY.PEEK[], UID STORE, MWI 0/0 -> 1/0 -> 0/1
PASS  Asterisk took the NOANSWER route
```

SIP 与 RTP 在实验中使用明文回环。这里验证的是 Asterisk 实际路由、投递、取件和计数。首个分机由 Local 通道模拟，未连接外部中继、真实手机或推送服务。生产接入还须验证身份认证、主叫隐私、加密媒体、跨主机网络和持久化。
