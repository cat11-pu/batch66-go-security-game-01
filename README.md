# batch66-go-safety-auth-16

模块路径：`gsb/batch66-go-safety-auth-16`
包名：`task`
实现文件：`ws_fed_reply_binding.go`
用例目录：`tests/`

## 题面

联合回执的会话建立必须同时满足回复地址逐字一致、上下文原样回传与签发方归一相等，三项缺一不可，且一个请求只消费一个回执。

失败边界：联合登录的回执在校验后被接入了错误的会话：回复地址只差一段路径就被放行，上下文值被替换仍能换取会话，已经消费过的回执再次提交又生成了一个会话。

实现位置：模块 `gsb/batch66-go-safety-auth-16`，文件 `ws_fed_reply_binding.go`，包名 `task`，核心类型 `WsFedReplyBinding`。对外接口保持不变：`NewWsFedReplyBinding(cfg WsFedConfig) *WsFedReplyBinding`；`Config() WsFedConfig`；`SetNow(now time.Time)`；`RegisterIssuerAlias(alias, canonical string) error`；`RegisterRequest(req WsFedRequest) error`；`Lookup(requestID string) (WsFedRequest, bool)`；`Receipt(rec WsFedReceipt) (WsFedSession, error)`；`Expire() int`；`Stats() WsFedStats`；`Snapshot() ([]byte, error)`；`Restore(data []byte) error`。

落地规则：
初始与登记：
① 请求标识、回复地址、上下文值与签发方都必须非空；重复登记同一请求返回 ErrRequestExists；待完成记录受 MaxPending 限制，达到上限返回 ErrPendingBudget 且不登记。
② 签发方按别名登记表归一后比较，别名只能指向一个本名；别名与本名相同返回 ErrInvalidRequest，别名改指其他本名返回 ErrAliasConflict；未登记的别名不得视为与登记签发方等价。
转换与判定：
③ 回复地址必须与登记值逐字一致，不得做前缀、通配或大小写归一；查询参数顺序变化也视为不同的地址，不得通过。
④ 上下文值必须原样回传，缺失、截断或改写都返回 ErrContextMismatch；空值按非法回执处理。
⑤ 回执的签名标记由外部验签结果给出，本模块只负责在标记为真后继续后续绑定；签名标记为无效时返回 ErrSignatureInvalid，且不得继续比对地址、上下文或签发方。
⑥ 回执必须先找到仍待完成且未过期的请求；不存在返回 ErrRequestNotFound，已消费返回 ErrReceiptReplayed，超过 ReceiptWindow 返回 ErrRequestExpired。
⑦ 地址、上下文与签发方三项全部一致才建立会话，并返回请求标识、签发方与签发时刻；一个请求只消费一个回执。
⑧ 签名有效但上下文属于另一请求时，同样按上下文不符拒绝，不得借用另一请求的会话。
⑨ 同一回执重放不得再建立会话；被拒绝的回执不改变请求的待完成状态，也不消费任何名额。
终态、快照与统计：
⑩ Expire 扫描待完成记录并把超过 ReceiptWindow 的请求记为过期并返回数量；正好等于窗口仍可提交。
⑪ Lookup 只返回仍待完成且未过期的请求；Stats 报告待完成、已消费、已拒绝与已过期数量，拒绝计数覆盖除过期之外的所有失败回执，过期只计入过期数量。
⑫ 快照必须保留待完成请求、已消费记录、别名表与统计；恢复后已消费回执仍被拒绝，别名冲突关系仍生效；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时需要给出地址被追加路径时的拒绝结果、已消费回执重放前后的会话数量，以及同一请求并发提交回执时成功建立的会话数。

硬约束：
- 并发/原子：同一请求的并发回执只能有一个成功建立会话。
- 快照/恢复：待完成、已消费、过期与别名表必须随快照往返，恢复不得复活已消费回执。
- 上限/预算：待完成记录受上限约束，达到上限失败关闭且不占用名额。

## 运行方式

```bash
go test ./...
```
