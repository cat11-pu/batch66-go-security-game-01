# batch66-go-safety-auth-04

模块路径：`gsb/batch66-go-safety-auth-04`
包名：`task`
实现文件：`caller_attestation_passport.go`
用例目录：`tests/`

## 题面

令牌核验必须始终维持同一组契约：证明级别只由签发者声明并由签名覆盖，证书链每次核验都重校并锚定登记可信根，转接方只能追加声明；字段改写、号码越权、链路不符或令牌过期都判为不可信。

失败边界：呼叫身份令牌在核验方得到互相矛盾的结论：主叫号码被改写仍判为可信；转接方把部分证明改成完全证明后令牌照常通过；证书链的根换成同名自签证书仍被认到登记可信根。签发时刻超前、号码越权的令牌也被当作可信放行。

实现位置：模块 `gsb/batch66-go-safety-auth-04`，文件 `caller_attestation_passport.go`，包名 `task`，核心类型 `CallerAttestationPassport`。对外接口保持不变：NewCallerAttestationPassport(cfg CallerConfig) *CallerAttestationPassport；Config() CallerConfig；SetNow(now time.Time)；RegisterTrustAnchor(anchorID string, cert ChainCert) error；RegisterIssuer(subject string, key []byte) error；RegisterDiversionParty(entity string, key []byte) error；RegisterNumberScope(subject string, numbers []string) error；Issue(req IssueRequest, chain []ChainCert) (CallerToken, error)；AppendDiversion(token CallerToken, entity string, level AttestationLevel) (CallerToken, error)；Verify(token CallerToken, chain []ChainCert) (CallerVerdict, error)；Stats() CallerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 可信根标识与证书主体都须非空，重复登记返回 ErrAnchorExists；签发者、转接方的主体与密钥都须非空，重复登记分别返回 ErrIssuerExists 与 ErrPartyExists。
② 号码授权范围按证书主体登记，号码列表不能为空；同一主体再次登记以最后一次为准。
转换与判定：
③ Issue 要求主叫、被叫、主体非空，证明级别只能是部分证明或完全证明，过期时刻晚于签发时刻，任一项不符返回 ErrInvalidRequest。
④ Issue 只接受已登记签发者；未登记主体返回 ErrIssuerNotFound；证书链须逐级衔接并终止于登记可信根，用途、时效、主体不符或根只是同名证书都返回 ErrUntrusted。
⑤ 签发令牌时把主叫、被叫、证明级别、签发时刻、过期时刻与证书链摘要一起纳入签名；令牌字段任何改写都导致核验失败。
⑥ 主叫号码必须落在该证书主体的授权范围内，越权号码返回不可信；被叫标识必须与令牌逐字一致，不做未登记的规范化。
⑦ 证书链必须在核验时刻重校用途与时效并终止于登记可信根；链摘要与令牌记录不一致返回不可信。
⑧ 转接方只能追加声明，不得提升证明级别；提升或使用未知级别返回 ErrLevelEscalation，未登记转接方返回不可信。
⑨ 转接链按追加顺序逐条核验，每条声明都须由对应转接方签名；顺序、实体或级别被改写都返回不可信，条数受 MaxDiversions 限制，超限返回 ErrDiversionLimit。
⑩ 令牌过期或签发时刻超偏移都判为不可信；核验不缓存跨被叫结论，同一令牌换被叫重核必须重比签名与号码范围。
⑪ 核验失败统一返回 ErrUntrusted，成功返回带可信标记、主叫、被叫、证明级别与转接条数的结论；转接后仍以原始签发者与证书链为锚。
终态、快照与统计：
⑫ 快照保留可信根、签发者密钥、转接方密钥、号码范围与计数；恢复后已签发令牌仍按原结论核验；Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有登记不变。

验收口径：需交回证明级别改写与转接方越级追加的判定、号码越权令牌的结论，以及快照恢复后原令牌与新增转接声明的差异。

硬约束：
- 并发/原子：并发核验同一令牌必须得到一致结论。
- 快照/恢复：快照必须往返可信根、签发者密钥、转接方密钥、号码范围与计数。
- 确定性/顺序：证明级别只由签发者声明并由签名覆盖，转接方提升必须失败；证书链锚定登记可信根且每次重校时效；转接声明按追加顺序逐条验签。
- 上限/预算：转接声明条数受 MaxDiversions 约束。

## 运行方式

```bash
go test ./...
```
