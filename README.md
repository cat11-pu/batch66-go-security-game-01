# batch66-go-safety-auth-12

模块路径：`gsb/batch66-go-safety-auth-12`
包名：`task`
实现文件：`temporary_access_pass.go`
用例目录：`tests/`

## 题面

临时通行凭据只能在签发时固定的启用窗口内换取一次，换取后即绑定设备与会话，未完成强因子登记不得申请长期会话，作废后凭据整体失效。

失败边界：临时通行凭据在首次换取之后仍能被第二次换取：同一凭据被两个设备先后使用，第二次还拿到了新的会话。启用窗口已经结束的凭据照样可以换取；有的凭据只完成换取、没有登记强因子，却已经能申请长期会话。凭据在窗口开始之前就被接受，登记强因子之后临时凭据也没有整体作废。

实现位置：模块 `gsb/batch66-go-safety-auth-12`，文件 `temporary_access_pass.go`，包名 `task`，核心类型 `TemporaryAccessPass`。对外接口保持不变：NewTemporaryAccessPass(cfg PassConfig) *TemporaryAccessPass；Config() PassConfig；SetNow(now time.Time)；Issue(req PassRequest) (PassRecord, error)；Redeem(passID, deviceID, purpose string) (Redemption, error)；EnrollStrongFactor(passID, method string) (PassRecord, error)；RequestLongTermSession(passID string) (Redemption, error)；CloseSession(sessionID string) error；Void(passID string) error；Lookup(passID string) (PassRecord, bool)；Stats() PassStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 签发要求凭据标识、主体、用途非空，启用窗口的起止时刻都非零且结束晚于开始；不满足返回 ErrInvalidPassRequest，重复标识返回 ErrPassExists。
② 启用窗口由签发时的请求确定，跨度不得超过 MaxWindow；超过返回 ErrWindowTooLong，签发不产生记录；窗口签发后不得延长或提前。
转换与判定：
③ 换取要求凭据标识、设备标识、用途非空；未知凭据返回 ErrPassUnknown。
④ 当前时刻早于启用窗口起点返回 ErrPassNotYetActive；到达或晚于窗口终点返回 ErrPassExpired；两种情况都不改变凭据状态，窗口边界恰好到期时按已过期处理。
⑤ 只有已签发状态的凭据可以换取；已换取、已登记或已作废的凭据再次换取返回 ErrPassRedeemed 或 ErrPassVoided。
⑥ 换取时用途必须与签发用途一致，否则返回 ErrPassPurpose；换取成功后凭据进入已换取状态并绑定设备与会话，记录换取时刻，把换取次数置为 1，返回的会话标记强因子未完成。
⑦ 同一凭据只能换取一次；换取后未登记强因子就断开时，凭据保持已换取并继续占用设备绑定，不得回到已签发状态。
⑧ 登记强因子要求凭据已换取；未换取返回 ErrPassNotRedeemed，已作废返回 ErrPassVoided；重复登记同一凭据视为成功，不改变已登记时刻。
⑨ 未完成强因子登记就申请长期会话返回 ErrStrongFactorMissing，凭据保持已换取；完成登记后申请成功，返回的会话标记强因子已完成，临时凭据在长期会话发放后整体作废。
⑩ 同一设备换取不同临时凭据时，已绑定其他凭据的设备不得再次绑定，返回 ErrDeviceBound；设备绑定随换取建立、随作废解除。
终态、快照与统计：
⑪ 作废后凭据不得再换取、登记强因子或申请长期会话，统一返回 ErrPassVoided；重复作废同样返回 ErrPassVoided；关闭会话只结束会话，不改变凭据状态。
⑫ 快照保留凭据状态、设备与会话绑定、换取与登记时刻以及计数器；恢复后已换取的凭据不得重新换取，已登记的强因子不得丢失；Stats 返回凭据总数、各状态数量、会话数与设备数。

验收口径：换取与重复换取的拒绝结论、未登记强因子时的会话申请结果，以及并发换取后的会话计数与状态分布都需要交回。

硬约束：
- 并发/原子：同一凭据的并发换取只能有一次成功，其余返回已换取。
- 快照/恢复：凭据状态、设备绑定与强因子标记必须随快照往返，恢复后不得回到可再次换取的状态。
- 窗口：启用窗口由签发时固定，窗口外一律失败关闭。
- 一次性：同一凭据至多产生一个会话。

## 运行方式

```bash
go test ./...
```
