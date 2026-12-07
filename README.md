# batch66-go-safety-auth-02

模块路径：`gsb/batch66-go-safety-auth-02`
包名：`task`
实现文件：`eap_msk_binding.go`
用例目录：`tests/`

## 题面

EAP 会话绑定必须始终维持同一组契约：绑定值只由扩展主会话密钥、外层身份、证书主体与当前代数决定，不同会话不得得到相同绑定值；缺少扩展主会话密钥、身份与证书不一致、主体为空或绑定过期都整轮失败并只回传统一错误码。

失败边界：同一终端在两个接入服务上使用相同的证书主体，却得到了可以互换的通道绑定值；仅更换密码套件的重协商之后，旧绑定值仍然被接受；还有握手没有导出扩展主会话密钥，绑定确认却照常通过。外层身份与证书主体不一致的会话也没有整轮失败，而是走到了认证通过。

实现位置：模块 `gsb/batch66-go-safety-auth-02`，文件 `eap_msk_binding.go`，包名 `task`，核心类型 `EapMskBinding`。对外接口保持不变：NewEapMskBinding(cfg EapConfig) *EapMskBinding；Config() EapConfig；SetNow(now time.Time)；StartSession(sessionID, outerIdentity string) (EapSession, error)；CompleteTLSHandshake(sessionID string, hs TlsHandshake) (EapSession, error)；ConfirmBinding(sessionID string) (EapSession, error)；VerifyBinding(sessionID string, binding []byte) error；Renegotiate(sessionID string, hs TlsHandshake) (EapSession, error)；Session(sessionID string) (EapSession, bool)；Abort(sessionID string) error；Stats() EapStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 会话标识与外层身份都必须非空，重复开启返回 ErrSessionExists；未失败的会话数量受 MaxSessions 限制，超出返回 ErrSessionBudget，已失败会话不占名额。
转换与判定：
② 只有 EapStarted 状态的会话可以消费握手；其余状态返回 ErrStateViolation，已失败会话返回统一错误码 ErrAuthenticationFailed。
③ 握手必须携带扩展主会话密钥标记与非空密钥，缺失时整轮失败并返回 ErrAuthenticationFailed，不得改用弱导出函数。
④ 外层身份必须与证书主体逐字一致；不一致时整轮失败，失败原因只回传统一错误码 ErrAuthenticationFailed，不暴露具体比对分支。
⑤ 证书主体为空或含通配符时一律不通过；登记为匿名外层身份的例外只在主体非空时放行。
⑥ 握手通过后把绑定值、外层身份、证书主体与代数 1 登记为同一会话，绑定值必须同时受会话标识与代数约束，不同会话不得得到相同绑定值。
⑦ ConfirmBinding 只接受 EapBindingReady 状态；重复确认幂等，已通过会话再次确认返回原结论，未完成握手返回 ErrStateViolation。
⑧ VerifyBinding 只接受当前代数的绑定值；旧代数绑定值返回 ErrBindingStale，其他不符返回 ErrBindingMismatch，当前值返回成功。
⑨ Renegotiate 只能从已通过会话发起；重协商必须重新导出绑定值并把代数加一，旧绑定值立即失效，会话回到待确认状态。
⑩ 任何重协商都推进代数并重新导出，即使只更换密码套件；重协商缺少扩展主会话密钥、身份不一致或主体为空都整轮失败。
终态、快照与统计：
⑪ Abort 幂等，重复中止视为成功；中止后的会话不得再确认、校验或重协商，未知会话返回 ErrSessionNotFound。
⑫ 快照保留会话、绑定历史、代数与重协商计数；恢复后旧代数绑定值仍是过期状态，新绑定值仍可校验；Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变。

验收口径：需交回握手缺少扩展主会话密钥时的失败状态、身份不一致与重协商前后的代数变化，以及快照恢复后旧绑定值的校验结论。

硬约束：
- 并发/原子：绑定值导出必须与会话登记原子完成，并发确认同一会话只能一个通过结论。
- 快照/恢复：快照必须保留会话、绑定历史、代数与重协商计数，恢复后旧代数绑定过期、新绑定值仍可校验。
- 确定性/顺序：绑定值只由扩展主会话密钥、身份与代数决定，同一输入在任何调用顺序下稳定；未导出绑定值不得确认，旧代数立即失效。
- 上限/预算：未失败会话数量受 MaxSessions 约束。

## 运行方式

```bash
go test ./...
```
