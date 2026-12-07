# batch66-go-safety-other-03

模块路径：`gsb/batch66-go-safety-other-03`
包名：`task`
实现文件：`policy_bundle_rollback_guard.go`
用例目录：`tests/`

## 题面

策略包版本水位只增不减，签名必须由当前信任代际或登记重叠代际内的密钥产生并覆盖版本与摘要；任一步校验失败都不得改变现行策略、水位与统计，包内自带信任根声明不作为信任依据。

失败边界：策略包加载后出现回退：一个版本号更低的包覆盖现行策略，已接受水位跟着下降；另一个包的签名密钥不在信任根集合里，却被当作有效签名接受；还有包在内容里声明信任根，加载器直接采信。事后核对发现三次加载都没有改动拒绝计数，现行策略却已被替换。

实现位置：模块 `gsb/batch66-go-safety-other-03`，文件 `policy_bundle_rollback_guard.go`，包名 `task`，核心类型 `PolicyBundleRollbackGuard`，负责信任根登记、代际轮换、签名校验、版本水位与策略生效。对外接口保持不变：NewPolicyBundleRollbackGuard(cfg GuardConfig) *PolicyBundleRollbackGuard；Config() GuardConfig；RegisterTrustRoot(keyID string, generation int) error；RotateTrustRoots(generation int) error；TrustedKeys() []TrustRoot；Load(bundle PolicyBundle) (LoadResult, error)；Current() (PolicyView, bool)；Watermark() int；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 包必须携带非空内容、64 位十六进制摘要、签名密钥标识与非空签名，版本必须为正；缺项返回 ErrBadBundle，包大小超过 MaxBundleSize 返回 ErrLimitExceeded。内容为空与摘要格式不符分别拒绝，不能互相替代；结构校验先于内容比对与签名校验。
② 摘要必须等于包内容的 SHA-256，否则返回 ErrDigestMismatch；摘要按原始字节计算，不做换行或空白归一。
③ 签名载荷为密钥标识、版本与摘要按换行分隔后的 SHA-256；签名不符返回 ErrBadSignature。载荷只覆盖密钥标识、版本与摘要，不含包内其他字段。
④ 签名密钥必须属于当前信任代际或登记的重叠代际内；否则返回 ErrUntrustedSigner。代际差值超过登记重叠范围即不可信。
⑤ 信任代际只能前进：回退返回 ErrGenerationRegression，相同代际幂等成功。轮换只改变旧根准入资格，不删除旧根。
⑥ 同一密钥标识不得登记到不同代际，冲突返回 ErrTrustRootConflict；信任根数量超过 MaxTrustRoots 返回 ErrLimitExceeded。同一密钥同一代际重复登记视为成功，不占名额。
转换与判定：
⑦ 包版本低于已接受水位返回 ErrRollback，现行策略、水位与接受计数不变。水位与现行策略只在接受路径更新。
⑧ 包版本等于水位时，摘要相同幂等成功，摘要不同返回 ErrVersionConflict。
⑨ 包版本高于水位且校验通过时原子生效：签名校验、版本比较与策略替换在同一临界区完成。并发加载只允许一个版本成为现行策略，不接受中间态。
⑩ 包内自带信任根声明一律不作为信任依据，也不得改变已登记集合。
⑪ 重叠期内旧代际签名与新根并存时，按登记重叠代际判定准入，超出范围一律拒绝。旧代际签名在重叠范围内仍可校验，但不得借此覆盖更高水位。
终态、快照与统计：
⑫ 失败加载不得改变现行策略与水位；快照保留信任根、代际、水位、现行策略与统计，畸形快照返回 ErrBadSnapshot 且现状不变。恢复后水位必须能继续拒绝回退包，并保留当前策略。

验收口径：验收时要交回回退包与冲突包被拒后的水位与现行策略、旧代际签名在重叠期内的准入结论，以及加载失败时的状态保持结果。

硬约束：
- 单调：已接受版本水位只增，回退包必须拒绝。
- 原子性：签名校验、版本比较与策略替换在同一临界区内完成。
- 上限：信任根数、重叠代际与包大小全部封顶。
- 快照：水位、现行策略与信任根集合必须随快照往返。任何失败路径都不得写水位或替换策略。

## 运行方式

```bash
go test ./...
```
