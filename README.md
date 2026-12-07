# batch66-go-safety-other-01

模块路径：`gsb/batch66-go-safety-other-01`
包名：`task`
实现文件：`key_version_window_arbiter.go`
用例目录：`tests/`

## 题面

密钥版本表与解密窗口下界必须始终单调：版本登记与当前版本切换只前进，新密文只用当前版本封装，解密只接受当前或窗口内的未封存版本，状态、当前版本与下界必须随快照往返。

失败边界：密钥轮换后审计记录有三段异常：新密文仍用上一代封装，解密端接受了低于下界的旧版本，恢复快照后下界退回更早的值。轮换前后的版本状态在快照里未完整保留，恢复后当前版本与下界对不上。凭据服务无法证明旧版本已退出使用。

实现位置：模块 `gsb/batch66-go-safety-other-01`，文件 `key_version_window_arbiter.go`，包名 `task`，核心类型 `KeyVersionWindowArbiter`，负责版本表、当前版本切换、窗口推进与封存。对外接口保持不变：NewKeyVersionWindowArbiter(cfg ArbiterConfig) *KeyVersionWindowArbiter；Config() ArbiterConfig；AddVersion(version, generation int, material string) error；Activate(ref VersionRef) error；Current() (VersionRef, bool)；Encrypt(plaintext string) (Ciphertext, error)；Decrypt(ct Ciphertext) (DecryptResult, error)；AdvanceWindow(lowerBound int) error；WindowLowerBound() int；Seal(ref VersionRef) error；Status(ref VersionRef) (KeyStatus, bool)；Stats() ArbiterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 首个版本必须是第 1 代第 1 号；同代版本号连续加一，跳号、重复、回退或跨代乱序返回 ErrVersionOrder；空密钥材料或非正版本号、代号返回 ErrInvalidVersion。登记先校验材料与编号，再决定是否写入版本表。
② 版本号按代际回绕：同代达到 MaxVersionPerGeneration 后只能新增下一代，新代首个版本号必须为 1，上一代全部版本在登记成功时封存。
③ 保留版本数超过 MaxVersions 或代号超过 MaxGenerations 返回 ErrLimitExceeded；被拒绝的登记不改变版本表、当前版本与下界。
转换与判定：
④ Activate 只接受未封存且版本号高于当前版本的登记版本；回退激活返回 ErrVersionOrder，未知版本返回 ErrVersionUnknown；被封存版本即使重新登记也不回到可用集合。Activate 不改变窗口下界，也不封存其他版本。
⑤ 新密文只用当前版本封装；无当前版本返回 ErrNoCurrentVersion；密文头同时携带版本号与代际。同一明文在当前版本下重复封装得到相同密文头与内容。
⑥ 解密只接受当前或窗口内未封存版本；当前版本等于窗口下界仍可解密；低于下界返回 ErrVersionBelowWindow，封存版本返回 ErrSealed，未启用版本返回 ErrKeyNotUsable。解密失败不消耗版本状态。
⑦ 密文头声明的版本与代际必须与内容内嵌值一致，不一致返回 ErrCiphertextMismatch。
⑧ AdvanceWindow 只前进：相同值幂等成功，回退返回 ErrWindowRegression，超过当前版本或非正值返回 ErrInvalidWindow。下界必须落在当前代际已登记的版本号范围内。
⑨ 推进时把低于新下界的版本封存，下界与版本状态在同一次变更内生效；失败不改变版本状态或下界。推进后低版本不再解密，也不回退使用上一代材料。
⑩ Seal 可封存非当前版本，重复封存幂等成功；封存当前版本返回 ErrSealCurrent，未知版本返回 ErrVersionUnknown。
终态、快照与统计：
⑪ 快照保留版本表、状态、当前版本、代际、下界与统计；恢复后不得回到旧下界或旧当前版本。AddVersion 必须从快照最大版本继续，不能重复旧号。
⑫ 畸形快照返回 ErrBadSnapshot 且现状不变；Stats 返回封装、解封与拒绝计数。拒绝路径必须递增计数，以核对失败关闭是否生效。

验收口径：验收时要交回轮换前后的版本状态表、窗口下界推进记录，以及低于下界与封存版本两类拒绝的结论。

硬约束：
- 单调：窗口下界与版本号只前进，任何失败都不回退。
- 原子性：窗口推进与版本状态切换在同一次变更内完成。
- 上限：保留版本数、单代版本数与代号全部封顶。
- 快照：版本状态、当前版本与窗口下界必须随快照往返。窗口下界不得因畸形快照而回退。

## 运行方式

```bash
go test ./...
```
