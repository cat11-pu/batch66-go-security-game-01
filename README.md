# batch66-go-safety-auth-14

模块路径：`gsb/batch66-go-safety-auth-14`
包名：`task`
实现文件：`password_modify_exop.go`
用例目录：`tests/`

## 题面

密码修改必须先核验旧口令并按引用的目录策略检查新口令，全部通过后原子替换并推进凭据代数，任何失败路径都不得改动口令、代数或更新时刻。

失败边界：目录密码修改在旧口令错误时仍然写入了新口令：请求带着错误的旧口令和合规的新口令，返回失败，但用户随后发现旧口令不能登录、新口令也不能登录。策略引用指向一个不存在的策略时，修改被当成默认策略放行；同一个请求提交两次，凭据代数被推进了两次。

实现位置：模块 `gsb/batch66-go-safety-auth-14`，文件 `password_modify_exop.go`，包名 `task`，核心类型 `PasswordModifyExop`。对外接口保持不变：NewPasswordModifyExop(cfg ExopConfig) *PasswordModifyExop；Config() ExopConfig；SetNow(now time.Time)；CreateSubject(subject, password string) error；DefinePolicy(policy PasswordPolicy) error；RetirePolicy(name string) error；Policy(name string) (PasswordPolicy, bool)；Modify(req PasswordModifyRequest) (ModifyResult, error)；Verify(subject, password string) bool；Record(subject string) (PasswordRecord, bool)；Stats() ExopStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 创建主体要求主体与口令非空；重复主体返回 ErrSubjectExists；创建后凭据代数为 1，更新时刻取当前时钟。
② 定义策略要求名称非空、最小长度为正；重复名称返回 ErrPolicyExists；策略数量受 MaxPolicies 限制，超过返回 ErrPolicyBudget。
转换与判定：
③ 修改请求要求主体、请求标识、新口令非空；不满足返回 ErrInvalidModifyRequest，不产生任何写入。
④ 未知主体返回 ErrUnknownSubject；旧口令证明为空返回 ErrMissingProof，不得走任何绕过旧口令的路径。
⑤ 旧口令与当前口令不一致返回 ErrOldPasswordMismatch；失败时旧口令仍然可用、凭据代数不变、更新时刻不变。
⑥ 策略引用为空、不存在或已退役返回 ErrPolicyNotFound；不得回退到默认策略，失败时同样不得修改任何状态。
⑦ 新口令必须按引用策略逐条检查长度、大写字母、数字与符号；任一条不满足返回 ErrPolicyViolation。
⑧ 新口令与旧口令相同时返回 ErrPasswordReused，不得替换，也不得推进凭据代数。
⑨ 全部检查通过后才原子替换口令、推进凭据代数并记录策略引用与更新时刻；失败路径不得留下部分写入，旧口令必须保持可用。
⑩ 同一请求标识重复提交时返回首次成功的结果，凭据代数不再推进；首次失败的同请求标识不产生可复用的结果。
⑪ 主体与策略彼此隔离：一个主体的修改不影响其他主体的口令与代数，一个策略的退役不影响其他策略；Verify 只按主体当前口令判定，Record 返回代数、策略引用与更新时刻。
终态、快照与统计：
⑫ 快照保留主体口令、凭据代数、策略引用、策略表与已应用请求结果；恢复后旧口令按快照中的当前口令判定，代数从原值继续推进；Stats 返回主体数、策略数、应用数、拒绝数与旧口令证明失败数。

验收口径：错误旧口令与缺失策略引用下的口令可用性结论、失败路径的代数计数，以及并发修改后的最终代数与生效口令都需要交回。

硬约束：
- 并发/原子：同一主体的并发修改只能有一次成功，其余请求按旧口令不再匹配失败。
- 原子：口令替换、代数推进与请求结果写入必须同步完成。
- 快照/恢复：凭据代数、策略表与已应用请求结果必须随快照往返。
- 幂等/顺序：每个请求标识至多产生一次成功写入。

## 运行方式

```bash
go test ./...
```
