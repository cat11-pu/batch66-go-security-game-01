# batch66-go-safety-auth-13

模块路径：`gsb/batch66-go-safety-auth-13`
包名：`task`
实现文件：`code_certificate_binding.go`
用例目录：`tests/`

## 题面

授权码只对登记时的调用方、证书指纹与令牌端点有效，换取时必须重新核验证书链与指纹，全部通过后授权码消费与绑定删除同步完成，不留下部分写入。

失败边界：授权码在换取时没有重新核对调用方证书：请求阶段用甲证书登记的授权码，被同一调用方的乙证书换走了令牌。证书签发方在请求之后被撤销信任，授权码仍然可以换取；授权码被消费后绑定记录还留着，重复换取又拿到第二份令牌。

实现位置：模块 `gsb/batch66-go-safety-auth-13`，文件 `code_certificate_binding.go`，包名 `task`，核心类型 `CodeCertificateBinding`。对外接口保持不变：NewCodeCertificateBinding(cfg BindingConfig) *CodeCertificateBinding；Config() BindingConfig；SetNow(now time.Time)；TrustIssuer(issuer string) error；RevokeIssuer(issuer string) error；RegisterRequest(req AuthorizationRequest) (AuthorizationCode, error)；Redeem(code string, cert CertInfo, endpoint string) (TokenGrant, error)；Lookup(code string) (AuthorizationCode, bool)；RevokeClient(clientID string) int；Stats() BindingStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 登记授权请求要求调用方、证书指纹、令牌端点非空，指纹为六十四位十六进制字符；不满足返回 ErrInvalidBindingRequest。
② 每个调用方的待换取授权码数量受 MaxPendingPerClient 限制，达到上限返回 ErrCodeBudget 且不签发；非正上限表示不限制。
③ 登记成功后授权码绑定调用方、指纹与端点，签发时刻取当前时钟；Lookup 返回未换取的绑定，未知或已换取时返回 false。
转换与判定：
④ 换取要求授权码非空；未知授权码返回 ErrCodeUnknown，已消费的授权码返回 ErrCodeConsumed。
⑤ 换取时端点必须与登记值一致，否则返回 ErrEndpointMismatch，绑定保持待换取。
⑥ 换取时必须重新核验证书链，不得复用登记阶段的结论：证书签发方必须在当前受信集合内，签发方被撤销信任后先前登记的授权码也不得换取，返回 ErrChainUntrusted。
⑦ 证书链要求非空、链首等于证书签发方、链上每一段非空；不满足返回 ErrChainMalformed。
⑧ 证书指纹必须与登记指纹一致，否则返回 ErrThumbprintMismatch；指纹相同但证书链不同时仍按链核验结果判定，不得只看指纹。
⑨ 全部核验通过后才消费授权码并删除绑定记录，同步发放令牌，令牌签发时刻取当前时钟；任一步失败不得消费授权码、不得发放令牌、不得留下部分写入。
⑩ 调用方轮换证书后，旧授权码的处置以登记指纹为准：旧授权码不能由新证书换取，也不会因为轮换自动变成可换取状态。
⑪ 撤销某个调用方的待换取授权码时，按其名下全部未换取记录计数并删除，返回删除数量；其他调用方的记录不受影响。
终态、快照与统计：
⑫ 快照保留待换取绑定、已消费标记、受信签发方集合与计数器；恢复后待换取记录仍可换取，已消费记录不得复活，受信集合不得回退；Stats 返回调用方数、待换取数、签发数、换取数、撤销数与受信签发方数。

验收口径：不同证书换取与端点不符的拒绝结论、撤销信任后的换取结果，以及并发换取的令牌份数与待换取计数都需要交回。

硬约束：
- 并发/原子：同一授权码的并发换取只能成功一次，其余请求统一失败且只发放一份令牌。
- 原子：消费授权码与删除绑定记录同步完成，失败时两者都不改变。
- 快照/恢复：受信签发方集合与已消费标记必须随快照往返。
- 绑定：授权码只对登记指纹与端点有效。

## 运行方式

```bash
go test ./...
```
