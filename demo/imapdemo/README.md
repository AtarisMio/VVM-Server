# 本地 VVM 演示的 IMAPS 取件接口

`Start` 只接受 `127.0.0.1:端口`，使用隐式 TLS，最低 TLS 1.2。主程序通过 `tls.Config` 强制校验客户端证书，并由信箱存储实现 `MailboxACL.Allow` 限定该证书可访问的信箱。`LOGIN` 仍需信箱口令。单独复用本包时，这两项证书检查需要调用方同时配置。

| 阶段 | 可用命令及限制 |
|---|---|
| TLS 建连 | `CAPABILITY`、`LOGIN`、`NOOP`、`LOGOUT`。账号和口令支持 atom 或引号字符串。 |
| 已登录 | `LIST` 仅返回 INBOX。`SELECT INBOX` 读写，`EXAMINE INBOX` 只读。服务器返回 UIDVALIDITY，RECENT 固定为 0。 |
| 已选择 | `SEARCH` 单选 ALL、SEEN、UNSEEN、DELETED 或 UNDELETED。`FETCH` 支持 UID、FLAGS、INTERNALDATE、RFC822.SIZE 和一种整封 MIME 取件方式。`STORE` 支持 FLAGS、+FLAGS、-FLAGS 及 .SILENT 形式，标志限 `\Seen`、`\Deleted`。上述三类命令均接受 UID 前缀。 |
| 删除与结束 | `EXPUNGE` 清除当前信箱所有已标记删除的邮件。读写状态下 `CLOSE` 也会执行清除。`LOGOUT` 不清除。 |

客户端先用 `UID SEARCH ALL` 获取 UID，再用 `UID FETCH 1:* (UID FLAGS BODY.PEEK[])` 预取。`BODY[]` 或 `RFC822` 在读写模式下会自动标已听。实际播放时可发送 `UID STORE 42 +FLAGS.SILENT (\Seen)`，其中 42 替换为对应 UID。其他终端通过重新查询标志同步状态。删除操作后请重新查询 UID 列表。

本包实现可由 Python `imaplib.IMAP4_SSL` 调用的 IMAP4rev1 子集，省略 STARTTLS、SASL、IDLE、分段取件、BODYSTRUCTURE、配额、元数据、问候语管理和实时跨会话通知。服务上限为同时 16 条连接，握手 5 秒，单条命令 8192 字节，读取 90 秒，写入 20 秒。单连接认证失败 3 次后断开。

在 `demo` 目录执行 `go test -race -count=1 -v ./imapdemo`。检查 `TestPythonIMAPLib` 已运行，缺少 Python 3 时该项会跳过。测试使用临时身份和内存邮件。
