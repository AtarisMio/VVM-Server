# Yak VVM 客户端测试样本

这两份 EML 由参考服务的实际入箱代码生成，不含通话录音或账户凭据。音频为本地产生的正弦波。无需登录网络即可做解析、账户归属和播放测试。

| 样本 | IMAP 归属 | 预期音频 | 预期文字 |
|---|---|---|---|
| [6002.eml](6002.eml) | 6002，UID 1 | 1 秒，440 Hz | 一段 UTF-8 示例文字 |
| [6003.eml](6003.eml) | 6003，UID 1 | 2 秒，660 Hz | 无转写附件，界面隐藏文字区 |

两份样本的主叫相同，UID 都为 1。先读 [expected.json](expected.json) 中的信箱和 UIDVALIDITY 作为模拟会话上下文，再把原始字节交给 MIME 解析器。验证两条均能出现且分属不同账户，避免按主叫或 UID 跨账户合并。生产归属来自已认证会话，邮件中的 To 仅用于交叉核对。两条录音的编码都是 G.711 μ-law WAVE。

## 从交付包根目录执行

```sh
python3 -B examples/yak/samples.py
python3 -B examples/yak/samples.py --live
```

第一条仅依赖 Python 3.9+ 标准库。第二条还需要 Go 1.24+、支持 TLS 1.3 的 Python 和 macOS 或 Linux 的 /dev/fd。它会自动启动一个临时实例，使用 HTTPS 产生一次合成来电，**不订阅 MWI**。随后两台模拟设备只通过 IMAPS 取件，验证 UIDVALIDITY、UNDELETED、预取保留未听、双向设置已听和恢复标删。测试身份和口令只通过进程管道传输。不会向实际电话或通知服务发送请求。

若要重新生成这些样本，可运行 `python3 -B examples/yak/samples.py --generate`。该命令通过 Go overlay 载入 [生成用例](fixture_test.go.txt)，在调用 [store.deposit](../../demo/store.go) 和 [envelope](../../demo/media.go) 后写回本目录的 EML 和 expected.json。日期、UIDVALIDITY 和 MIME 边界每次会变化。该操作不改动服务端源码。

[SIP MWI 与双端验证](../../demo/verify.py)另行检查计数、证书及撤权。[PBX 录音验证](../asterisk/README.md)用于测试电话转接。以上脚本是协议参考客户端，Yak 应用的实际播放、后台和设备证书选取仍需在目标版本上验收。
