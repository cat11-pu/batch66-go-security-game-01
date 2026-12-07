# batch66-go-safety-auth-19

模块路径：`gsb/batch66-go-safety-auth-19`
包名：`task`
实现文件：`ssh_signing_confirm.go`
用例目录：`tests/`

## 题面

每次签名都必须独立确认，确认逐字绑定请求会话与数据摘要，密钥使用前必须通过有效期与次数检查，签名结果只覆盖本次请求。

失败边界：签名服务在持有人只确认一次后连续签出了两份不同摘要，确认还能被挪到另一条请求会话上使用，密钥过期后仍能签出结果。

实现位置：模块 `gsb/batch66-go-safety-auth-19`，文件 `ssh_signing_confirm.go`，包名 `task`，核心类型 `SshSigningConfirm`。对外接口保持不变：`NewSshSigningConfirm(cfg SigningConfig) *SshSigningConfirm`；`Config() SigningConfig`；`SetNow(now time.Time)`；`RegisterKey(key SigningKey) error`；`LookupKey(keyID string) (SigningKey, bool)`；`Submit(req SignRequest) (PendingSignRequest, error)`；`LookupRequest(requestID string) (PendingSignRequest, bool)`；`Confirm(requestID, sessionID, digest string) (Confirmation, error)`；`Sign(requestID, confirmID string) (Signature, error)`；`Stats() SigningStats`；`Snapshot() ([]byte, error)`；`Restore(data []byte) error`。

落地规则：
初始与登记：
① 密钥登记必须给出标识、指纹与非负使用上限；有效期结束不得早于开始；重复标识返回 ErrKeyExists。
② 提交签名请求要求请求标识、密钥标识、请求会话与数据摘要非空，摘要必须是 64 位小写十六进制；不满足返回 ErrInvalidRequest。
③ 提交时密钥不存在返回 ErrKeyNotFound，密钥在提交时刻已过期返回 ErrKeyExpired；重复请求标识返回 ErrRequestExists。
④ 待确认请求记录提交时刻且只可签署一次；LookupRequest 只返回尚未签署的请求。
转换与判定：
⑤ 确认必须携带请求标识、请求会话与数据摘要；三者与待确认请求逐字一致才返回确认标识，否则返回 ErrConfirmBinding。
⑥ 每次签名都要独立确认；同一确认只能使用一次，重复使用返回 ErrConfirmConsumed；同一请求只能签署一次，重复签署返回 ErrRequestSigned。
⑦ 确认窗口从确认时刻起算；超过 ConfirmWindow 的确认不能用于签名，返回 ErrConfirmExpired；正好等于窗口仍可使用。
⑧ 签名前检查密钥有效期与使用上限；密钥过期返回 ErrKeyExpired，次数用尽返回 ErrKeyBudget；密钥未设上限时使用配置中的每密钥上限，两者都未设才视为不限；签署时先定位待确认请求再定位确认，请求不存在返回 ErrRequestNotFound，确认不存在返回 ErrConfirmNotFound。
⑨ 一次确认绑定一个请求会话与一个摘要；把确认用于另一摘要或另一会话的请求一律返回 ErrConfirmBinding，且不消耗密钥次数。
⑩ 签名结果只返回请求标识、密钥标识、会话、摘要与签出结果，不回传请求原文；签出结果只由密钥标识、请求会话、数据摘要与请求标识决定；不同请求即使摘要相同也各自独立确认，提交后追加的数据不属于本次签出覆盖范围。
终态、快照与统计：
⑪ Stats 报告密钥数、请求总数、待签署数、已签署数、确认数与被拒绝数；拒绝计数覆盖所有失败签署。
⑫ 快照保留密钥、待确认请求、确认、已使用次数与统计；恢复后已签署请求仍不可再签，确认仍不可重复使用；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时需要给出一次确认后第二个摘要的判定、确认被换到另一会话时的错误，以及密钥过期后签署的结果。

硬约束：
- 逐次/绑定/时效：每次签名都要独立确认，确认必须绑定请求会话与数据摘要，密钥使用前必须检查过期与次数上限。
- 并发/原子：同一确认的并发签署只能产生一个签名并使用一次次数。
- 快照/恢复：待确认、已签署、确认消费与使用次数必须随快照往返。
- 上限/预算：密钥使用次数受上限约束，达到上限失败关闭。

## 运行方式

```bash
go test ./...
```
