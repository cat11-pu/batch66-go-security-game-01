# batch66-go-safety-auth-05

模块路径：`gsb/batch66-go-safety-auth-05`
包名：`task`
实现文件：`fedcm_assertion_broker.go`
用例目录：`tests/`

## 题面

中介断言必须始终维持同一组契约：来源按完整源逐字绑定，断言只对本次选中的未撤回账户签发一次且换取后失效；未登记来源、已撤回账户、元数据缺失或重复出示都返回空结果且不暴露账户存在。

失败边界：浏览器中介的账户选择出现越权签发：登记源的同后缀子域拿到了断言；账户撤回后旧断言仍能换到会话；同一断言重复出示又创建了第二个会话。请求方元数据缺失的选择跳过了来源核验，未登记来源也能看到账户选择。

实现位置：模块 `gsb/batch66-go-safety-auth-05`，文件 `fedcm_assertion_broker.go`，包名 `task`，核心类型 `FedcmAssertionBroker`。对外接口保持不变：NewFedcmAssertionBroker(cfg FedcmConfig) *FedcmAssertionBroker；Config() FedcmConfig；SetNow(now time.Time)；RegisterIssuer(issuerID string, key []byte) error；RegisterOrigin(origin, issuerID string) error；RegisterAccount(issuerID, accountID string) error；RevokeAccount(issuerID, accountID string) error；BeginSelection(origin string, metadata RequestMetadata) (Selection, error)；SelectAccount(selectionID, accountID string) (AssertionRequest, error)；IssueAssertion(req AssertionRequest) (Assertion, error)；RedeemAssertion(assertion Assertion, origin string) (BrokerSession, error)；Stats() FedcmStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 签发方标识与密钥都须非空，重复登记返回 ErrIssuerExists；来源只能绑定已登记签发方，未登记签发方返回 ErrIssuerNotFound，重复来源返回 ErrOriginExists。
② 来源按完整源逐字比对，不得按后缀、子域或大小写规整；未登记来源、同后缀子域与尾斜杠变体都返回空结果 ErrEmptyResult，不透露账户是否存在。
③ 账户登记要求签发方已存在，重复登记返回 ErrAccountExists；撤回要求账户已登记，未知账户返回 ErrAccountNotFound，重复撤回算成功。
④ BeginSelection 只对登记来源开启选择，每次选择生成独立选择标识与挑战值；请求方标识与回调地址都须非空，缺失时返回空结果且不做来源放行。
⑤ 待处理选择数量受 MaxPendingSelections 限制，超出返回 ErrSelectionBudget；签发断言后不再占名额。
转换与判定：
⑥ SelectAccount 只能选择一个属于该选择签发方且未撤回的账户；未知、已撤回或重复选择同一选择都返回空结果。
⑦ 每个选择只绑定一个账户；断言请求必须携带选择标识、来源、签发方、账户、挑战值与元数据摘要，任一字段不符都不得签发。
⑧ IssueAssertion 只对已选定账户的选择签发一次；同一选择重复签发返回空结果，有效期由 AssertionTTL 决定，非正按五分钟处理。
⑨ RedeemAssertion 只接受来源与断言一致的换取；来源不符、签名不符、过期或账户已撤回都返回空结果，不创建会话。
⑩ 断言一次性使用，重复出示返回空结果；换取后的会话必须记录来源、签发方与账户，且同一断言并发换取只能成功一次。
⑪ 同一签发方多账户时，断言只绑定本次被选中的账户，不得回退到其他账户；不透明来源不得退化为允许所有来源。
终态、快照与统计：
⑫ 快照保留签发方密钥、来源绑定、账户撤回标记、选择状态、已换取断言与计数；恢复后已撤回账户仍不可选、已换取断言仍被拒绝；Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有状态不变。

验收口径：需交回同后缀来源与已撤回账户的选择结果、同一断言重复换取的会话计数，以及快照恢复后已换取断言与撤回账户的判定。

硬约束：
- 并发/原子：同一断言的并发换取只能创建一个会话，其余必须返回空结果。
- 快照/恢复：快照必须往返签发方密钥、来源绑定、账户撤回标记、选择状态、已换取断言与计数。
- 确定性/顺序：来源按完整源逐字绑定，不得用后缀或缓存结论放宽；每次选择只签发一个一次性断言，换取后立即失效。
- 上限/预算：待处理选择数量受 MaxPendingSelections 约束。

## 运行方式

```bash
go test ./...
```
