# batch66-go-safety-auth-06

模块路径：`gsb/batch66-go-safety-auth-06`
包名：`task`
实现文件：`did_verification_rotation.go`
用例目录：`tests/`

## 题面

同一标识文档的验证方法必须按版本登记，版本只能前进且方法标识在整份文档内唯一；验签只接受目的匹配、未退役且处于重叠期的方法，文档停用后全部方法立即失效且不可回退。

失败边界：同一标识文档连续发布多个版本后，验签方仍能用上一版的方法通过校验；文档停用后，同标识的新方法又被登记进来；两个历史版本共用一个方法标识也没有被拒绝。下游因此无法确认某个方法是否仍然有效。

实现位置：模块 gsb/batch66-go-safety-auth-06，文件 did_verification_rotation.go，包名 task，核心类型 DidVerificationRotation。对外接口保持不变：NewDidVerificationRotation(cfg RotationConfig) *DidVerificationRotation；Config() RotationConfig；SetTick(tick int64) error；Tick() int64；PublishVersion(docID string, version uint64, predecessorDigest string, methods []MethodSpec) (string, error)；AddMethod(docID string, version uint64, spec MethodSpec) error；AddPurpose(docID, methodID string, purpose Purpose) error；RetireMethod(docID, methodID string) error；DeactivateDocument(docID string) error；ResolveMethod(docID, methodID string, at int64) (VerificationMethod, error)；VerifySignature(docID, methodID string, purpose Purpose, keyMaterial string, at int64) error；Overlap(docID string) (OverlapInfo, bool)；Stats() RotationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 时钟只能前进，SetTick 回拨返回 ErrInvalidRequest；解析与验签时刻须在 0 到当前时刻之间并含两端，否则返回 ErrInvalidRequest。
② 第一版必须是版本 1 且前驱为空；后续版本必须是上一版加一，前驱必须等于上一版摘要，指向更早版本的前驱同样拒绝；违反分别返回 ErrVersionOrder 与 ErrPredecessorMismatch；非 1 版本遇到不存在的文档返回 ErrDocumentNotFound。
③ 方法标识在整份文档内只能出现一次，同版重复或与历史版本重复都整版拒绝并返回 ErrDuplicateMethod；方法登记要求标识与公钥材料非空、目的至少一个且只取四个已知目的，NotBefore 非负，NotAfter 为 0 表示不设终点；同一公钥材料可分属两个方法，但目的按方法各自判定。
④ AddMethod 只接受最新版本，否则返回 ErrNotLatestVersion；AddPurpose 只作用于最新版本，未知目的与重复目的分别返回 ErrInvalidRequest 和 ErrPurposeExists；重叠期内的旧方法不得追加目的或更换公钥材料。
转换与判定：
⑤ 解析顺序固定：文档不存在、方法不存在、文档停用、方法退役、未到起点、到达终点分别返回 ErrDocumentNotFound、ErrMethodNotFound、ErrDocumentDeactivated、ErrMethodRetired、ErrMethodNotYetValid、ErrMethodExpired；最新版本可用，上一版本仅在窗口内可用，更早版本返回 ErrMethodNotInOverlap。
⑥ 重叠窗口以新版本发布时刻为起点，长度取 RotationConfig.OverlapTicks，左闭右开；发布第三版时第一版窗口作废；Overlap 返回当前窗口，没有版本更换时返回 false。
⑦ VerifySignature 先按上一条解析，请求目的必须是认证、断言、能力调用之一且包含在方法目的中，否则返回 ErrPurposeMismatch；公钥材料必须逐字相等，否则返回 ErrKeyMismatch；只登记密钥协商目的的方法不能验签。
终态、快照与统计：
⑧ RetireMethod 立即让方法不可用，重复退役返回 ErrMethodRetired；DeactivateDocument 是终态，之后解析、验签、登记、发布、追加目的都返回 ErrDocumentDeactivated，且不得再启用任何标识。
⑨ Stats 中 Documents 为文档数，Versions 为版本总数，ActiveMethods 为最新版本中未退役的方法数，Overlapping 为上一版本中未退役且在窗口内的方法数，RetiredMethods 为退役总数，Deactivated 为已停用文档数。
⑩ 并发登记同一标识只能有一个成功，其余返回 ErrDuplicateMethod；发布与追加必须整份生效或整份不生效；Snapshot 导出全部版本、摘要、方法、窗口、退役与停用标记及时钟，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot 且保持原状态。

验收口径：应给出重叠窗口的起止时刻与旧方法在窗口内外各一次的解析结论、停用后同标识登记的拒绝计数，以及快照往返后的窗口与退役标记。

硬约束：
- 并发/原子：并发登记以整份文档为单位原子生效。
- 快照/恢复：快照必须完整往返，恢复后不得重发旧标识。
- 确定性/顺序：时钟与版本摘要构成单向顺序。
- 上限/预算：窗口、停用与退役按左闭右开判定。

## 运行方式

```bash
go test ./...
```
