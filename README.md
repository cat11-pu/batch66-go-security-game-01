# batch66-go-safety-auth-15

模块路径：`gsb/batch66-go-safety-auth-15`
包名：`task`
实现文件：`cwt_confirmation.go`
用例目录：`tests/`

## 题面

持有者令牌只有在确认声明合法且签名同时覆盖挑战值与完整令牌摘要时才可使用，无确认声明不得回退为 bearer，挑战只能消费一次。

失败边界：持有者令牌在出示时没有真正校验确认声明：把确认声明整段去掉、按 bearer 令牌出示也能通过。确认声明里的公钥材料为空时，服务退回 bearer 处理；两个确认声明引用同一密钥时，后一个覆盖前一个。签名只覆盖令牌摘要、不覆盖挑战值，同样被接受；挑战已经过期，签名却仍然有效。

实现位置：模块 `gsb/batch66-go-safety-auth-15`，文件 `cwt_confirmation.go`，包名 `task`，核心类型 `CwtConfirmation`。对外接口保持不变：NewCwtConfirmation(cfg ConfirmationConfig) *CwtConfirmation；Config() ConfirmationConfig；SetNow(now time.Time)；RegisterHolderKey(key HolderKey) error；RevokeHolderKey(keyID string) error；Digest(token CwtToken) (string, error)；IssueChallenge(token CwtToken) (Challenge, error)；Present(p Presentation) (VerifyResult, error)；PendingChallenge(tokenID string) (Challenge, bool)；Stats() ConfirmationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 登记持有者密钥要求密钥标识与公钥材料非空；重复标识且材料相同视为成功，材料不同返回 ErrKeyConflict。
② 撤销密钥要求标识已登记，未知返回 ErrKeyUnknown；撤销后该密钥不得再签发挑战或通过出示，重复撤销视为成功。
③ 令牌要求令牌标识、主体非空且签发时刻非零；不满足返回 ErrInvalidToken。
转换与判定：
④ 令牌没有任何确认声明时返回 ErrConfirmationMissing，不得按 bearer 令牌处理。
⑤ 确认方式必须落在 AcceptedModes 内，否则返回 ErrModeRejected；确认声明的密钥标识、公钥材料缺失返回 ErrConfirmationInvalid，不得回退到 bearer。
⑥ 确认声明的密钥标识在全令牌内只能出现一次；两个确认声明引用同一密钥时返回 ErrDuplicateConfirmation，不得由后一个覆盖前一个。
⑦ 签发挑战要求确认声明的密钥已登记且未撤销；未登记返回 ErrKeyUnknown，已撤销返回 ErrKeyRevoked；同一令牌已有未过期且未使用的挑战时返回同一个挑战值，挑战的签发时刻取当前时钟，过期时刻为签发时刻加 ChallengeWindow。
⑧ 出示时必须同时提供挑战值、令牌摘要与覆盖项；挑战不存在返回 ErrChallengeUnknown，已使用返回 ErrChallengeUsed，过期返回 ErrChallengeExpired；全部匹配时放行，返回结果同时标记核验通过。
⑨ 签名密钥标识必须与确认声明一致，否则返回 ErrSignatureKeyMismatch；令牌摘要必须等于完整令牌的摘要，否则返回 ErrDigestMismatch。
⑩ 覆盖项必须同时包含挑战值与完整令牌摘要；只覆盖令牌摘要、只覆盖挑战值或覆盖项为空都返回 ErrSignatureCoverage，不得放行。
⑪ 挑战过期后即使签名覆盖完整且摘要正确也不接受；挑战只能使用一次，成功出示后再次出示同一挑战返回 ErrChallengeUsed。
终态、快照与统计：
⑫ 快照保留密钥登记与撤销标记、挑战的已用标记与过期时刻以及计数器；恢复后已用挑战不得复活，未用挑战仍可出示；Stats 返回密钥数、已撤销数、已发挑战数、待答挑战数、放行数与拒绝数。

验收口径：无确认声明与缺挑战覆盖的拒绝结论、挑战消费前后的计数，以及快照恢复后已用与未用挑战的区分结果都需要交回。

硬约束：
- 并发/原子：同一挑战的并发出示只能有一次成功，其余返回已使用。
- 声明校验：确认声明必须与允许的确认方式匹配，无声明不得按持有者令牌处理；确认密钥标识在令牌内唯一。
- 覆盖完整性：签名必须同时覆盖挑战值与完整令牌摘要，缺一不得放行。
- 快照/恢复：密钥撤销标记、挑战已用标记与计数器必须随快照往返。

## 运行方式

```bash
go test ./...
```
