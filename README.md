# batch66-go-safety-net-05

模块路径：`gsb/batch66-go-safety-net-05`
包名：`task`
实现文件：`proxy_credential_scope.go`
用例目录：`tests/`

## 题面

代理认证必须始终按跳隔离：凭据只在其登记跳有效，挑战与授权都绑定当前跳、请求方法与对端，源站返回的挑战不得用于当前跳；跨跳复用凭据、缺少当前跳认证、把凭据透传源站以及转发前未剥离代理认证头都必须失败，且前跳的授权状态不得被继承。

失败边界：经过两级代理的请求在第二跳被拒绝，可第一跳刚完成认证；把第一跳的凭据原样带到第二跳后，第二跳把它当成自己的凭据放行，凭据因此跨跳复用。另一些请求在转发给源站时仍携带代理认证头，源站返回的认证挑战又被当成当前跳挑战，导致下游反复弹出认证。同一份凭据在两个跳之间来回使用时，审计事件无法说明是哪一跳批准了请求，前跳的授权状态也不会因换跳而失效，请求因此被重复认证。根因是凭据作用域、挑战绑定与转发前剥离没有按跳隔离。

实现位置：模块 `gsb/batch66-go-safety-net-05`，文件 `proxy_credential_scope.go`，包名 `task`，核心类型 ProxyCredentialScope。对外接口保持不变：NewProxyCredentialScope(cfg ScopeConfig) *ProxyCredentialScope；Config() ScopeConfig；SetNow(now int64)；RegisterHop(name string, kind HopKind, realm string) error；UnregisterHop(name string) error；RegisterCredential(hop, peer, secret string) error；IssueChallenge(hop, method string) (Challenge, error)；Authenticate(hop, method, peer, secret string) error；GrantFor(hop string) (Grant, bool)；PrepareForward(hop string, headers map[string]string) (map[string]string, []string, error)；StripReply(hop string, headers map[string]string) (map[string]string, []string)；Stats() ScopeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 跳登记要求名称、类别与域非空，否则返回 ErrInvalidRequest；重复登记返回 ErrHopExists；跳数受 MaxHops 约束，超限返回 ErrHopBudget。
② 源站跳只能最后登记；源站之后不得再追加代理跳，重复源站也返回 ErrHopOrder。
③ 凭据只能登记到代理跳，源站跳返回 ErrOriginHop，未登记跳返回 ErrHopNotFound；空对端或空密钥返回 ErrInvalidRequest。
④ 同一跳同一对端重复登记相同凭据视为成功，换成不同密钥返回 ErrCredentialExists；同一对端可以在不同跳分别登记。
转换与判定：
⑤ 只有代理跳可以签发挑战，源站跳返回 ErrOriginHop，方法为空返回 ErrInvalidRequest；挑战绑定当前跳与请求方法，签发时刻为当前逻辑时钟，到期时刻为签发时刻加 ChallengeTTL。
⑥ 新挑战替换该跳旧挑战，旧方法随即失效；用旧方法认证返回 ErrMethodMismatch。
⑦ 认证必须存在该跳未到期挑战，缺失返回 ErrChallengeMissing，过期返回 ErrChallengeExpired。
⑧ 凭据只在其登记跳有效；把第一跳凭据拿到第二跳使用返回 ErrCredentialScope，不得默认继承前一跳的认证结果。
⑨ 认证成功消费挑战并签发授权，授权绑定跳、方法与对端，签发时刻为当前逻辑时钟，到期时刻为签发时刻加 GrantTTL；同一挑战只能成功一次，重复认证返回 ErrChallengeMissing。
⑩ 授权到期后不得继续转发，GrantFor 返回 false，PrepareForward 返回 ErrNoGrant。
⑪ 转发前必须剥离代理认证头，名称大小写不敏感；其他头原样保留，原始头集合不得被修改；未登记跳返回 ErrHopNotFound。
终态、快照与统计：
⑫ 源站应答中的代理认证挑战与当前跳挑战必须分开处理，不得据此签发授权；并发认证同一挑战只能有一个成功；快照保留跳顺序、凭据、挑战、授权与计数，空或损坏快照返回 ErrBadSnapshot 且状态不变。

验收口径：验收时需给出跨跳凭据与旧方法认证的拒绝理由、同一挑战并发认证的成功次数，以及快照恢复后待用挑战的认证结论。

硬约束：
- 并发/原子：并发认证同一挑战只有一个成功。
- 快照/恢复：跳顺序、凭据与授权必须随快照往返。
- 确定性/顺序：凭据作用域固定在当前跳，跨跳复用必须失败；挑战绑定当前跳与请求方法，换跳或换方法即失效。
- 上限/预算：跳数受上限约束。

## 运行方式

```bash
go test ./...
```
