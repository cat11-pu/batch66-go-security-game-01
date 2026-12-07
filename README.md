# batch66-go-safety-auth-18

模块路径：`gsb/batch66-go-safety-auth-18`
包名：`task`
实现文件：`sshd_hostbased_gate.go`
用例目录：`tests/`

## 题面

主机基认证必须同时满足主机密钥来自登记集合、声明主机名与登记一致、来源地址属于该密钥、账号在允许清单内，任一层失败都关闭认证入口且不回退。

失败边界：主机基认证在主机密钥仍然有效时放过了错误的来源：登记的是甲主机，请求声明乙主机却被接受；来源地址不在登记列表里也能通过；认证失败后发起方还能继续尝试口令，绑定层次并不完整。

实现位置：模块 `gsb/batch66-go-safety-auth-18`，文件 `sshd_hostbased_gate.go`，包名 `task`，核心类型 `SshdHostbasedGate`。对外接口保持不变：`NewSshdHostbasedGate(cfg HostbasedConfig) *SshdHostbasedGate`；`Config() HostbasedConfig`；`SetNow(now time.Time)`；`RegisterHostKey(key HostKey) error`；`RevokeHostKey(fingerprint string) error`；`AllowAccount(hostName, account string) error`；`LookupHostKey(fingerprint string) (HostKey, bool)`；`LookupAllow(hostName string) (AllowEntry, bool)`；`Authenticate(req HostbasedRequest) (AuthResult, error)`；`Stats() HostbasedStats`；`Snapshot() ([]byte, error)`；`Restore(data []byte) error`。

落地规则：
初始与登记：
① 主机密钥登记必须给出指纹、主机名与至少一个非空来源地址；重复指纹返回 ErrHostKeyExists；同一主机可以登记多个密钥，地址按密钥各自绑定。
② 撤销未知指纹返回 ErrHostKeyNotFound，重复撤销视为成功且不重复计数。
③ 允许清单按主机名登记账号；主机名必须已有登记密钥，否则返回 ErrHostNotFound；重复登记同一账号视为成功，账号按字面比较，星号不具备通配含义。
转换与判定：
④ 签名标记无效返回 ErrSignatureInvalid；指纹未登记返回 ErrHostKeyNotFound；已撤销的主机密钥即使签名有效也返回 ErrHostKeyRevoked。
⑤ 声明主机名必须与密钥登记的主机名完全一致，否则返回 ErrHostNameMismatch。
⑥ 来源地址必须在该密钥登记的地址集合内，否则返回 ErrSourceMismatch；地址与主机名分属不同密钥时同样拒绝。
⑦ 远端账号必须在声明主机名的允许清单内，否则返回 ErrAccountNotAllowed。
⑧ 认证失败时结果中的回退标记必须为假，不得提供口令或其他较弱方式；失败不返回任何会话材料，也不得带有指纹、主机名或账号等部分身份。
⑨ 每个来源地址的失败次数受 MaxFailuresPerSource 限制；达到阈值的那次仍返回本次失败原因，之后该来源的认证一律返回 ErrSourceLocked；成功一次清零该来源的失败次数；来源锁定后的尝试只返回 ErrSourceLocked，不再增加拒绝计数。
⑩ 并发认证必须原子地更新失败计数与接受计数，同一来源不会因并发而绕过上限。
终态、快照与统计：
⑪ 认证成功返回指纹、主机名、账号与接受时刻；Stats 报告主机密钥数、已撤销数、允许清单条目数（按主机名计数）、接受数、拒绝数与锁定来源数。
⑫ 快照必须保留密钥、撤销标记、允许清单、来源失败计数与锁定状态；恢复后计数继续累计；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时需要给出声明另一主机名时的错误、失败后回退标记的取值，以及来源达到失败上限后的后续判定。

硬约束：
- 密钥/地址/不回退：主机密钥必须来自登记集合，来源地址必须与声明主机及登记地址一致，失败不得回退到更弱方式。
- 并发/原子：同一来源的失败次数与锁定判定必须原子更新。
- 快照/恢复：失败计数、锁定状态与撤销标记必须随快照往返。
- 上限/预算：失败次数受上限约束，达到上限后失败关闭。

## 运行方式

```bash
go test ./...
```
