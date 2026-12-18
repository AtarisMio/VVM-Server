# 附录 · GSMA TS.46 接口与验收对照

本表依据 [GSMA TS.46 v2.0 表 3（第 7–8 页）](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=7) 展开 13 节。§2.8 有两类要求，因此列 14 行。M 表示必选，O 表示可选，条件项按实现路径判定。产品要求与验收场景由本项目设计。最后一列是交付时需要执行的测试，不能据此推定演示程序已经通过这些测试。

依据 [§1.4（第 5 页）](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=5)，接口符合性不能按功能拼凑或按比例声明。当前 Demo 验证 SIP 录音入箱和客户端取件的可行性，尚不具备 TS.46 完整符合性。链接指向协议正文，涉及字段类型、条件必填项、错误码与示例时，以对应版本原文为准。

| 条款与场景 | v2.0 | 完整产品要求 | 当前 Demo | 产品验收场景 |
|---|---|---|---|---|
| [§2.1 取件](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=8) | M | 依据表 4 核对 IMAP 命令及限制，处理身份验证、配额、元数据、媒体协商、多部件 MIME、收件时间、UID 与标志位。以账户、信箱、UIDVALIDITY 和 UID 作为缓存索引。预取保留未听状态，播放后同步 `\Seen`。 | **部分**。提供 [IMAPS 命令子集](../demo/imapdemo/README.md)、G.711 μ-law WAV 整封下载、可选文本及已听和删除标志。缺少完整命令集、媒体协商和多格式转码。 | 两设备预取相同 UID，均保持未听。一端播放后另一端刷新为已听。删除、撤销、清除后重连校准。切换 UIDVALIDITY 时丢弃旧索引。跨账号同 UID 无串信。 |
| [§2.2 客户端投递语音](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=21) | M | 提供 SMTP 提交与认证，限制发件身份、收件范围和语音 MIME。按规定处理回复、转发、原件及投递失败回执。单独评审历史认证算法与现行安全策略的兼容性。 | **缺失**。SIP 来电经 RTP 录音直接写入本地信箱，未开放 SMTP。 | 认证用户提交语音并由收件人取回。未知收件人产生 DSN。拒绝伪造发件人、无认证中继和非法附件。 |
| [§2.3 用户自助设置](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=26) | O | 支持电话语音菜单（TUI）密码、语言和通用选项变更，检查会话授权、旧密码与参数范围。 | **缺失**。 | 修改后重新进入 TUI，确认生效。错误旧密码、未知语言及跨账户操作均不得修改状态。 |
| [§2.4 结束新手引导](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=29) | O | 认证后允许通过 `XCLOSE_NUT` 完成新用户引导，更新用户状态并通知终端。 | **缺失**。 | 新用户完成引导后状态转为 Ready，重新进入 TUI 不再重复播放。未认证请求被拒。 |
| [§2.5 转写服务控制](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=30) | O | 支持按 UID 申请转写及自动转写的启停、期限和失败反馈。异步替换时关联原 UID 并保留已听状态。 | **仅展示结果格式**。内置模拟来电的预设文本可与音频同封取回。无识别引擎、命令受理或异步替换。 | 对有效 UID 下单，等待结果后仍能播放原音，列表只保留一条。未知 UID、过期订阅和识别失败均有明确结果。停用后新留言不再自动转写。 |
| [§2.6 问候语与语音签名](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=32) | O | 在 Greetings 文件夹管理个性问候语与姓名录音，支持上传、启用、删除和默认回退。禁止向 INBOX 追加问候语。 | **缺失**。 | 上传并启用两个同类型录音，按序号规则选播。删除所有启用项后恢复系统问候语。 |
| [§2.7 开通状态](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=35) | M | 建立 Unknown、Provisioned、New、Ready、Blocked 五种状态。分别控制 IMAP 准入和通知策略，处理激活、去激活、引导完成与封禁。 | **缺失**。静态信箱及证书授权仅用于本地访问控制。 | 逐状态核对表 9。New 和 Ready 可进入信箱，其余拒绝。未知和待激活状态不发 SYNC，封禁状态单独核对通知规则。 |
| [§2.8 短信认证与开停](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=37) | M | 实现终端查询状态、激活、去激活以及服务端 STATUS 与所选 OTP 流程。校验来源、目标、端口、版本、字段和时效，控制短信暴露面。 | **缺失**。不读取或发送运营商短信。 | 在隔离短信网关执行激活、状态回读、去激活，确认授权随状态更新。未知来源、过期验证码和重放请求均无法获取凭据。 |
| [§2.8 新留言触发](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=40) | 无 Push 为 M，有 Push 为 O | 缺少完整 Push 通道时以 SYNC 短信触发新留言同步。清理过期消息或问候语变更时按配置触发。客户端收到提示后重新查信箱。 | **模拟**。仅本地事件，缺少真实短信触发。 | 关闭 Push，确认新留言产生 SYNC 短信。乱序或重复触发后只出现一个 UID。漏通知后主动刷新可恢复。 |
| [§2.9 消息与命令互通](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=56) | M | 按附录 B 的 A–L 类构建互通样本，覆盖两类认证、语音、视频、传真、空来电、号码留言、DSN、MDN、语音投递、问候语与签名。将未知类型降级成可识别的占位记录。 | **部分**。只演示语音取件及附带文本。 | 对每类样本核验解析、必填头、编码和异常响应。空来电不生成伪造音频，回执不计作新语音。 |
| [§2.10 Push 客户端注册](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=56) | O | 选用 Push 路径时提供注册、验证码或密码证明、令牌更新和注销。支持一个号码多台设备、一台设备多个号码及可配置上限。 | **缺失**。本地 HTTPS 播放页面未实现上述注册接口。 | 同一个信箱分别绑定手机和平板，手机再绑定第二个信箱。轮转和解绑一条关系后，其他有效关联仍能收通知。 |
| [§2.11 Push 通知](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=61) | O | 处理 STATUS、NEW_MESSAGE 及可选 PASSWORD。按系统平台选择通道，将加密载荷投递到每个有效设备。每台设备单独跟踪结果并独立重试。 | **模拟**。记录本地 NEW_MESSAGE 事件，无平台投递或终端解密。 | 两台设备各用自己的密钥解密。一个令牌失效不影响另一台。无权设备不能解密，锁屏或平台明文载荷不包含凭据、录音和转写。 |
| [§2.12 设备令牌验证服务](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=63) | O | 有平台验证服务时按平台核对令牌所属应用和授权属性。无该服务时评估 §2.10 的密码挑战路径，验证通过再绑定。 | **缺失**。 | 错误应用、已撤销令牌和验证服务超时均不能建立新绑定。挑战重放无效。 |
| [§2.13 客户端认证](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=64) | M，至少一种 | 在 STATUS 短信和 OTP 短信加凭据 Push 两条路径中至少实现一种。评估 GBA 或 OpenID Connect。将本项目的设备证书授权与账户开通分层处理。 | **自建认证**。IMAPS 与 HTTPS 使用 mTLS。IMAP 另校验信箱口令。缺少两条标准开通认证路径。 | 通过实际选定路径获取凭据并登录。对错误设备证书、过期验证码、撤销授权及跨账户请求逐一拒绝，日志中不留认证材料。 |

## 交付时需单独核验的边界

- **转写附件的关联。** 根据 [§2.1.5，第 20–21 页](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=20)，可在 `text/plain` 部件携带 `X-Transcription`，其中 `Source-ID` 对应该转写部件自身的 `Content-ID`。若异步生成新邮件替换旧邮件，可用 `X-Original-Msg-UID` 指向旧 UID。验收时分别检查首次取回已含文本、先有语音后有文本以及识别失败三条路径。
- **产品扩展。** SIP 接听、RTP 录音、MWI、浏览器播放、设备证书绑定属于本项目的集成设计。SIP MWI 可提示有新留言，录音和文本仍从信箱取回。投递入口与取件客户端分开验收，替换任一端不得改变既有信箱数据。
- **发布依据。** 逐项核对 [§3 所引用的邮件、IMAP 与 SMTP 规范](https://www.gsma.com/newsroom/wp-content/uploads/TS.46-v2.0.pdf#page=65)，存档双方版本、客户端能力、测试样本、脱敏结果和偏差清单。涉及旧式 DIGEST-MD5 时遵循 [RFC 6331](https://www.rfc-editor.org/rfc/rfc6331) 的弃用指引，记录安全策略和互通差异。
- **v3.0 复核。** [GSMA 于 2025 年 1 月 28 日发布的 v3.0 介绍](https://www.gsma.com/get-involved/working-groups/gsma_resources/ts-46-visual-voicemail-interface-specification/)确认包含客户端注册等功能。此表只标注已核对的 v2.0 要求。实施 v3.0 前须取得 GSMA 正式全文和目标厂商的接口原文，逐项复核表 3、认证方式、注册参数、令牌校验、载荷加密、M/O 条件与错误码，对已变化条款另建版本差异记录。
