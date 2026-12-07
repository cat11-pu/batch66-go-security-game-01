# batch66-go-safety-auth-01

模块路径：`gsb/batch66-go-safety-auth-01`
包名：`task`
实现文件：`ap_subkey_confirmation.go`
用例目录：`tests/`

## 题面

服务凭据交换必须始终维持同一契约：子密钥只能来自认证符，确认证明只绑定本次登记的子密钥，应用数据只在双向确认完成后按严格递增序号收发；重放、错绑或未就绪一律失败关闭且不改变既有登记。

失败边界：服务凭据交换的记录出现互相矛盾的结论：一部分发起方在认证符里携带子密钥，服务端却用服务凭据的会话密钥回确认，后续应用报文的完整性校验全部失败；另一些发起方在确认尚未完成时就收到应用数据，连接被错误标记为可用。没有子密钥的认证符被当作正常交换放行，重放的认证符甚至覆盖先前的子密钥登记。

实现位置：模块 `gsb/batch66-go-safety-auth-01`，文件 `ap_subkey_confirmation.go`，包名 `task`，核心类型 `ApSubkeyConfirmation`。对外接口保持不变：NewApSubkeyConfirmation(cfg ApConfig) *ApSubkeyConfirmation；Config() ApConfig；SetNow(now time.Time)；RegisterService(serviceID string, sessionKey []byte) error；BeginExchange(auth Authenticator) (ApExchange, error)；IssueConfirmation(exchangeID string) (ApRep, error)；AcceptConfirmation(exchangeID string, rep ApRep) error；Disconnect(exchangeID string) error；Exchange(exchangeID string) (ApExchange, bool)；SealApplicationData(exchangeID string, payload []byte) ([]byte, error)；OpenApplicationData(exchangeID string, sealed []byte) ([]byte, error)；Stats() ApStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 服务标识与会话密钥都须非空，重复登记同一服务返回 ErrServiceExists；未登记服务的认证符一律拒绝，返回 ErrServiceNotFound。
② BeginExchange 要求发起方标识、服务标识与时间戳齐全，认证符时间戳必须落在 ReplayWindow 内，超出返回 ErrStaleAuthenticator；同一发起方同一服务上的同一时间戳只能消费一次，重复返回 ErrReplay。
③ 认证符未携带子密钥时按失败关闭处理，返回 ErrSubkeyMissing，不得改用服务凭据的会话密钥继续。
④ 认证符校验通过后登记子密钥并交换推进到子密钥已登记；未断开的交换数量受 MaxExchanges 限制，超出返回 ErrExchangeBudget，非正上限不限制。
转换与判定：
⑤ IssueConfirmation 只用该交换登记的子密钥对认证符时间戳与确认挑战值重算证明，状态不符返回 ErrStateViolation；同一交换重复签发须得到相同证明。
⑥ AcceptConfirmation 缺少证明返回 ErrConfirmationMissing，证明不符返回 ErrConfirmationMismatch，两种情况都把交换置为断开；证明正确才进入双向可用。
⑦ 未完成双向确认前 SealApplicationData 与 OpenApplicationData 返回 ErrNotReady；只签发未接受确认不算通道建立。
⑧ AP-REP 被剥离时，仅收到应用数据不构成确认，通道保持未建立并按断开处理。
⑨ 应用数据必须用子密钥保护并携带只增序号；接收侧只接受严格递增序号，重复或倒退返回 ErrSequenceReplay，内容被改写返回 ErrIntegrity。
⑩ Disconnect 幂等，重复断开视为成功；断开后的交换不得再签发确认或收发应用数据，未知交换的确认、断开或应用数据操作都返回 ErrExchangeNotFound。
⑪ 同一发起方重发同一认证符但更换子密钥时，按重放拒绝并且不替换已登记的子密钥。
终态、快照与统计：
⑫ 快照保留已消费时间戳、服务密钥、交换状态与收发序号；恢复后重放仍被拒、已就绪交换仍可收发；Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变。

验收口径：需交回子密钥确认前后的交换状态、重放与序号重放的拒绝计数，以及快照恢复后同一认证符的时间戳消费结论。

硬约束：
- 并发/原子：认证符时间戳一次性消费与交换创建须原子完成，并发发起同一认证符只能一个成功。
- 快照/恢复：快照须往返已消费时间戳、服务密钥、交换状态与收发序号，恢复后重放结论与收发能力不变。
- 确定性/顺序：确认证明须绑定登记子密钥，不得回退会话密钥；未完成双向确认前拒绝应用数据，接收序号严格递增。
- 上限/预算：未断开交换数量受 MaxExchanges 约束。

## 运行方式

```bash
go test ./...
```
