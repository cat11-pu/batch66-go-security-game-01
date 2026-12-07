# batch66-go-safety-auth-10

模块路径：`gsb/batch66-go-safety-auth-10`
包名：`task`
实现文件：`macaroon_caveat_chain.go`
用例目录：`tests/`

## 题面

根签名绑定根授权范围，转授只能追加限定；第三方限定必须找到绑定同一根签名与限定标识的 discharge，逐条求值只能收窄不能扩大，任何字段改写或缺失都整链拒绝。

失败边界：转授后的授权凭据还能拿到根范围之外的权限；核验方删掉一条第一方限定后签名仍然通过；第三方限定拿不到 discharge 也被当作满足。这些现象让核验方无法确认限定链是否完整，也无法确认最终权限是否真的被收窄。限定链必须能被独立核验，核验方只看凭据本身与 discharge 就能得出结论。

实现位置：模块 gsb/batch66-go-safety-auth-10，文件 macaroon_caveat_chain.go，包名 task，核心类型 MacaroonCaveatChain。对外接口保持不变：NewMacaroonCaveatChain(cfg MacaroonConfig) *MacaroonCaveatChain；SetTick(tick int64) error；Tick() int64；Issue(resource string, actions []string, expiresTick int64) (Macaroon, error)；Attenuate(mac Macaroon, caveat Caveat) (Macaroon, error)；Verify(mac Macaroon, discharges []Discharge) (Grant, error)；CheckAction(mac Macaroon, discharges []Discharge, action string) error；Caveats(mac Macaroon) ([]Caveat, error)；Stats() MacaroonStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Issue 要求根密钥、资源与动作集非空，动作不重复；到期时刻必须晚于当前逻辑时钟，否则返回 ErrExpired；动作集按升序返回。
② 根签名绑定资源、动作集与到期时刻，链签名在根签名之上绑定全部限定；字段被改写、限定被删除或顺序变化都返回 ErrBadSignature。
③ Attenuate 只追加限定，不修改入参凭据；限定标识为空、类型未知或缺少该类型要求字段返回 ErrInvalidRequest。
④ 限定标识在一条链内唯一，重复追加返回 ErrDuplicateCaveat；转授不得删除或改写已有条件。
转换与判定：
⑤ 第一方动作限定只能把有效动作集收窄到该动作，动作不在根范围内返回 ErrScopeExceeded；多条动作限定交集为空返回 ErrScopeEmpty。
⑥ 第一方资源限定必须与根资源逐字相同，否则返回 ErrScopeExceeded；第一方到期限定不得晚于根到期时刻，晚于当前时钟返回 ErrExpired。
⑦ 第三方限定必须找到限定标识与根签名都匹配的 discharge，缺失返回 ErrDischargeMissing，多于一个匹配返回 ErrDischargeBinding；同一 discharge 不能同时满足两个不同限定。
⑧ discharge 的授权动作不得超出根范围，资源必须与根资源一致，到期时刻不得晚于根到期时刻；超出返回 ErrScopeExceeded，到期返回 ErrExpired。
⑨ Verify 逐条求值后返回剩余授权：资源、升序动作与最早到期时刻；没有剩余动作返回 ErrScopeEmpty；空限定链等于根授权，不等于无限制。
⑩ CheckAction 先求值整条链再判断动作是否在剩余授权内，不在返回 ErrScopeExceeded；Caveats 只校验签名并返回限定副本，不返回内部切片。
终态、快照与统计：
⑪ Stats 返回签发、追加、核验成功、核验拒绝与限定总数；Snapshot 导出根密钥、时钟与计数，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot 且保持原状；时钟只能前进，SetTick 回拨返回 ErrInvalidRequest。

验收口径：应给出删除一条限定与改写一条限定后的核验结论、第三方限定缺少 discharge 与跨根签名 discharge 的拒绝计数，以及快照往返后新旧实例的核验结果。

硬约束：
- 幂等/顺序：限定只能追加，第三方限定必须绑定根签名与限定标识。
- 上限/预算：求值结果只能等于或小于根范围，动作集与到期时刻只能收窄。
- 快照/恢复：根密钥、时钟与计数随快照往返。
- 完整性/绑定：根签名与链签名覆盖全部字段，任何改写都被拒绝。

## 运行方式

```bash
go test ./...
```
