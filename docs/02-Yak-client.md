# 02 · Yak 客户端适配与验收

## 首版用户体验

> **建议先做可手动配置的 IMAPS 收件箱。** 用户无需等待推送即可看到和收听留言。MWI 可作为下一项增量，推送注册、运营商激活和语音回复单独排期。

### P0　绑定一个 SIP 账户的信箱

| 设置 | 客户端要求 |
|---|---|
| 语音信箱开关 | 每个 SIP 账户可独立开关。禁用信箱不注销 SIP，SIP 临时离线不隐藏历史留言 |
| 服务器与端口 | 独立配置 IMAPS 主机和端口，建议默认 993，可覆盖。使用隐式 TLS 并校验服务端身份。本地示例端口动态分配 |
| 信箱登录 | 独立的登录名和口令。默认不复制 SIP 登录信息。敏感值由系统安全存储管理 |
| 客户端证书 | 按账户选择客户端身份，允许不同设备使用不同证书。此参考服务要求 mTLS 并另做 IMAP LOGIN。私有 CA 与客户端身份分栏 |
| 测试连接 | 区分服务不可达、证书无效、缺少客户端证书、认证失败和无权打开 INBOX。错误提示不回显口令或私钥 |

### P0　查找、播放和同步

- 「语音信箱」有独立入口，支持全部账户和单账户筛选。同一主叫留给两个账户的消息分别显示，账户标签不写入转写或短信。
- 每行显示所属账户、主叫或匿名、原始留言时间、时长、未听标记。详情支持播放、暂停、定位、显示可选转写和手动标为未听。
- 加载失败保留已缓存记录并提示重试。网络错误不能显示为「暂无留言」。证书失效只影响对应信箱。注销账户时移除凭据和该账户缓存。
- 只在实际开始播放或用户主动标记后写已听。下载、列表预取、展开文本或音频解码失败都不改变状态。下次同步时另一台设备跟随服务端状态。

## IMAPS 最小取件流程

以下命令按参考服务的实现编排。连接先完成 TLS 1.3 双向握手。每条命令使用独立标签并等待对应的完成响应。示例中的口令只表示占位，UID 1 取自当前 SEARCH 结果。

```text
A01 CAPABILITY
A02 LOGIN "6002" "<mailbox-password>"
A03 SELECT INBOX
A04 UID SEARCH UNDELETED
A05 UID FETCH 1 (UID FLAGS INTERNALDATE RFC822.SIZE)
A06 UID FETCH 1 (UID FLAGS BODY.PEEK[])
A07 UID STORE 1 +FLAGS.SILENT (\Seen)
A08 UID FETCH 1 (UID FLAGS)
A09 UID STORE 1 -FLAGS.SILENT (\Seen)
A10 LOGOUT
```

**执行时机**　A01–A05 枚举。A06 获取内容。只有播放开始后才执行 A07。A08 为同步或读回确认。A09 仅在用户选择「标为未听」时发送。

| 客户端处理 | 需要注意的服务端行为 |
|---|---|
| 缓存身份 | 以账户、服务器与信箱、文件夹、UIDVALIDITY、UID 为键。SELECT 返回的 UIDVALIDITY 改变时，丢弃旧索引与待写操作，全量重建 |
| 加载列表 | A05 不含主叫或转写。当前无 ENVELOPE、BODYSTRUCTURE 或分段 FETCH。先显示日期和状态，按可见行及大小限额用 PEEK 整封取件，超限提示按需下载 |
| 解析返回 | PEEK 响应名为 BODY[]，按 literal 声明的字节数读取。收件时直接请求 BODY[] 或 RFC822 会在读写会话提前置已听 |
| 再次同步 | 启动、回前台、联网、手动刷新和 MWI 到达时核对 UID 集及 FLAGS，不能只看最大 UID。当前无 IDLE，NOOP 不返回变化 |

**删除边界**　首版建议先不开放永久删除。可选的软删除用 +FLAGS.SILENT 设置 `\Deleted`，撤销用减号。读写模式下 CLOSE 和 EXPUNGE 会清除整个文件夹内所有已标删记录。正常断开使用 LOGOUT。详见 [IMAPS 命令清单](../demo/imapdemo/README.md)。

## 解析音频与文字，处理可选 MWI

### 同一封 MIME 中的附件

| 字段 | 处理规则 |
|---|---|
| Message-Context、From | 按 voice-message 识别语音。显示来电人，匿名或解析失败时显示未知。账户归属来自取件会话 |
| INTERNALDATE、Date | 当前服务两者表示入箱时间。优先用 INTERNALDATE，缺失时解析合法 Date，再转为本地时区。不得以补拉或通知时间覆盖 |
| Content-Duration | 当前服务返回整秒，向上取整。缺失时从可解码音频获取时长 |
| multipart/mixed | 遍历各部分并解码传输编码，不依赖文件名或顺序。参考音频为 audio/wav、codec=g711u、单声道 8 kHz，WAVE 格式码 7 |
| text/plain | [TS.46 §2.1.5](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=21) 的 X-Transcription 在文字部分。Source-ID 与该文字部分自己的 Content-ID 相等。没有转写则隐藏区域 |

预设文本的 `X-Demo-Source: fixture` 仅用于本地演示。正式客户端不能要求该字段。未来如支持异步转写替换，同一 UIDVALIDITY 内按 X-Original-Msg-UID 合并，保留原时间和状态。当前服务未实现替换流程。

### P1　SIP 消息等待指示

按账户配置订阅服务。使用 [RFC 3842](https://www.rfc-editor.org/rfc/rfc3842.html) 的 `message-summary`，解析 `application/simple-message-summary`。以下仅为通知正文示意。

```text
Messages-Waiting: yes
Message-Account: sip:6002@pbx.example
Voice-Message: 1/0 (0/0)
```

示例为 1 条未听、0 条已听，括号内是紧急计数。根据已验证的订阅对话映射账户，处理 NOTIFY 响应、续订、退订和重连。通知可以合并或漏达，取件后以实际信箱状态校正。不要按通知次数累加，也不要把通知写进聊天列表。

## 双方联调与验收

| 编号 | 给 Yak 的验证动作 | 预期结果 |
|---|---|---|
| Y01 | 将两份样本分配到 6002、6003，两个 UID 都是 1 | 同一主叫的两条录音不合并，每个筛选页各一条 |
| Y02 | 解析 6002 和 6003，先浏览再播放 | 6002 显示示例文字和 1 秒测试音，6003 仅有 2 秒测试音。浏览不置已听 |
| Y03 | 不订阅 MWI，设备离线时产生留言，次日打开应用 | 主动刷新补齐，显示原入箱时间。再次刷新无重复 |
| Y04 | 手机播放，平板刷新并标为未听 | 两端状态先同步为已听，再同步为未听。音频下载失败不置已听 |
| Y05 | 同一信箱连续收到相同 MWI，或推送完全丢失 | 角标一致，收听后刷新为 0 条未听，列表无重复 |
| Y06 | 客户端无证书、证书信箱不匹配，或撤销一台设备 | 对应连接或操作被拒。其他设备仍可正常取件 |
| Y07 | 服务器重启并重用 UID 1，UIDVALIDITY 改变 | 清除旧索引，不能用离线旧操作覆盖新留言 |

### 联调顺序

1. **离线解析**　将 [6002.eml](../examples/yak/6002.eml)、[6003.eml](../examples/yak/6003.eml) 和 [预期元数据](../examples/yak/expected.json) 导入单元测试。无需访问真实服务器。
2. **协议联调**　运行 [参考验证程序](../examples/yak/samples.py) 检查无 MWI 取件，再运行 [端到端脚本](../demo/verify.py) 检查 MWI 和证书隔离。脚本使用模拟客户端，不代表 Yak 真机已通过。
3. **客户端联测**　服务端提供设备可达的域名、信任链、每台设备的测试身份和脱敏测试信箱。Yak 团队确认 IMAP 库可关闭自动 IDLE、按需使用 PEEK 与自选证书，并反馈 MWI 订阅是否由现有 SIP 栈负责。

**不要求首版接入**　HTTPS 演示控制台、模拟来电按钮、SIP 录音、SMTP 上传、运营商短信激活、APNs 注册、自动转写管理和问候语编辑。
