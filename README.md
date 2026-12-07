# batch66-go-game-other-01

模块路径：`gsb/batch66-go-game-other-01`
包名：`task`
实现文件：`report_evidence_vault.go`
用例目录：`tests/`

## 题面

举报在封存时按登记序固定证据条目并给出根摘要，此后证据集合、顺序与根摘要不得增删改写；复核窗口以绝对截止时刻判定，撤回与裁决互斥且各自不可逆。

失败边界：对局结束后的举报入口最近出现两类异常：有的举报在封存之后仍能被追加新的证据，根摘要与证据条目数量对不上；有的举报被举报人撤回之后，裁决人再按封条查询却得到空结果，已经封存的证据仿佛从未存在。还有一份举报在裁决窗口到期后仍然可以裁决，同一个封条先后出现了两个相反的结论。排查发现，证据条目在封存时没有按登记顺序固定下来，撤回被当成了删除，窗口结束时刻又被反复重置。

实现位置：模块 `gsb/batch66-go-game-other-01`，文件 `report_evidence_vault.go`，包名 `task`，核心类型 `ReportEvidenceVault`。对外接口保持不变：NewReportEvidenceVault(cfg VaultConfig) *ReportEvidenceVault；Config() VaultConfig；SetNow(now time.Time)；Open(reportID, reporter string) error；AddEvidence(reportID string, entry EvidenceEntry) error；Seal(reportID string) (Seal, error)；Withdraw(reportID, reporter string) error；SubmitVerdict(reportID, rootDigest, outcome string) (Verdict, error)；SealInfo(reportID string) (Seal, bool)；Entries(reportID string) ([]EvidenceEntry, error)；Status(reportID string) (ReportState, error)；Remaining(reportID string) (time.Duration, error)；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() VaultStats。

落地规则：
初始与登记：
① 举报标识与举报人标识都不能为空或只含空白，重复开启同一举报返回 ErrReportExists，未开启的举报一律返回 ErrReportNotFound。
② 证据只能追加到草稿；条目标识与类别不能为空或只含空白，同一举报内条目标识不得重复，否则分别返回 ErrInvalidRequest 与 ErrDuplicateEvidence。
③ 单个举报的证据条数受 MaxEvidence 约束，达到上限后追加返回 ErrEvidenceBudget 且不改变已有条目。
转换与判定：
④ 封存要求至少一条证据，空草稿返回 ErrEmptyReport；封存时按登记顺序对条目标识、类别与内容摘要计算根摘要。
⑤ 封存后证据集合、顺序与根摘要固定，追加证据返回 ErrSealedImmutable；重复封存返回同一封条，不重新计时。
⑥ 封存把举报转入裁决中，裁决窗口按封存时刻加固定时长得到绝对截止时刻；剩余窗口只由绝对截止时刻与当前时刻决定。
⑦ 撤回只能由举报人发起，非举报人返回 ErrNotReporter；撤回把举报转入已撤回终态，封条与证据条目仍然保留且不可再追加。
⑧ 裁决必须携带封存根摘要，摘要与封条不一致时拒绝；只有裁决中的举报可以裁决。
⑨ 撤回与裁决互斥且都不可逆；已裁决或已撤回之后，另一种操作与重复进入其他终态都返回 ErrTerminal。
⑩ 同一裁决请求重放返回首次裁决与 nil；换成不同结论再提交返回首次裁决与 ErrVerdictLocked，原结论不变。
⑪ 截止时刻之后到达的撤回与裁决按窗口已关闭处理，返回 ErrWindowClosed，举报转入窗口关闭终态；截止时刻本身不再属于裁决窗口。
终态、快照与统计：
⑫ 快照保留举报、证据条目、封条、裁决、绝对截止时刻与当前时钟；恢复后剩余窗口按绝对截止时刻重新计算，不重新计时，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收需给出封存前后的根摘要、撤回后的终态与封条查询结果，以及窗口到期后两种操作各自的返回。

硬约束：
- 不可变：封存后证据集合、顺序与根摘要不可变，追加、删除或改写一律拒绝。
- 唯一终局：同一封条只能有一个终局结果，撤回与裁决互斥且都不可逆。
- 窗口/恢复：裁决窗口按绝对截止时刻判定，快照恢复不得延长或重置窗口。

## 运行方式

```bash
go test ./...
```
