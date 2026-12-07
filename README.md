# batch66-go-safety-auth-07

模块路径：`gsb/batch66-go-safety-auth-07`
包名：`task`
实现文件：`threshold_approval_combiner.go`
用例目录：`tests/`

## 题面

审批记录在登记时固化操作摘要、门限与签名者集合；每个签名者只计一份份额，合并前逐份核对摘要、身份与时段，只有同一摘要下不同签名者达到门限才产出完整签名，门限与封存状态不可回退。

失败边界：同一操作的审批份额来自两个不同摘要时仍被合并成完整签名；同一签名者用两把密钥各交一份份额，计数被算成两人；收集过程中把门限从三调到二，签名照样产出。审批记录是后续审计的凭据，这些现象让审计方无法证明某次操作真的获得了足够多不同签名者的同意。

实现位置：模块 gsb/batch66-go-safety-auth-07，文件 threshold_approval_combiner.go，包名 task，核心类型 ThresholdApprovalCombiner。对外接口保持不变：NewThresholdApprovalCombiner(cfg ThresholdConfig) *ThresholdApprovalCombiner；Config() ThresholdConfig；SetTick(tick int64) error；Tick() int64；RegisterOperation(spec OperationSpec) error；SetThreshold(opID string, threshold int) error；Operation(opID string) (Operation, error)；AddShare(opID string, share Share) error；Shares(opID string) ([]Share, error)；LookupShare(opID, signerID string) (Share, bool)；Combine(opID string) (CombinedSignature, error)；Stats() ApprovalStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 登记校验：操作标识与摘要非空，签名者至少一个、非空且不重复，人数超过 MaxSigners 视为非法；门限必须在 1 到签名者人数之间，否则返回 ErrInvalidThreshold；NotBefore 非负，NotAfter 为 0 表示不设终点。
② 操作标识全局唯一，重复登记返回 ErrOperationExists 且保留原登记；Operation 返回原摘要与原门限。
③ 门限在登记时固化：SetThreshold 只接受与当前值相同的调用并返回成功，调低或调高都返回 ErrThresholdFixed；合并之后连相同值也返回 ErrOperationSealed。
转换与判定：
④ AddShare 逐项核对：操作不存在返回 ErrOperationNotFound，签名者标识为空返回 ErrInvalidRequest，份额的操作标识不匹配返回 ErrOperationMismatch，摘要不匹配返回 ErrDigestMismatch，签名者未登记返回 ErrUnknownSigner，同一签名者重复提交返回 ErrDuplicateShare。
⑤ 份额时刻早于 NotBefore 或晚于当前时钟返回 ErrShareNotYetValid，达到 NotAfter 返回 ErrShareExpired；同一签名者即使换用另一把密钥提交，也只算一份，第二份按重复处理。
⑥ 合并前逐份核对已收份额的摘要、签名者与时刻，不得先拼接再校验；有效且不同的签名者数量不足门限返回 ErrThresholdNotMet，已收份额全部保留。
⑦ 达到门限后产出完整签名，签名者按标识升序排列；完整签名只由操作摘要、门限与各份额内容决定，与收集顺序无关；重复调用 Combine 返回同一签名与同一合并时刻，不重复计数。
⑧ 合并后操作封存，再提交份额返回 ErrOperationSealed；未达门限前份额可继续收集，超过窗口的旧份额不计入门限。
⑨ 不同操作的份额不能互相顶替：即使两个操作摘要相同，份额也必须绑定自己的操作标识，跨操作提交返回 ErrOperationMismatch。
⑩ 操作摘要被替换后，旧份额不得复用于新摘要，合并时按摘要不匹配拒绝。
终态、快照与统计：
⑪ Snapshot 导出操作、固定门限、份额、完整签名与时钟；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot 且保持原状。

验收口径：应给出同一签名者重复提交后的有效份额数、跨操作份额的被拒次数，以及门限达成前后 Combine 的签名与计数。

硬约束：
- 并发/原子：并发提交同一签名者只能有一份被接受，操作整体原子生效。
- 快照/恢复：门限、份额与封存标记随快照完整往返。
- 确定性/顺序：合并前逐份核对、门限登记后不可改；同一签名者只计一份、签名者升序、签名与收集顺序无关。
- 上限/预算：签名者人数受 MaxSigners 限制。

## 运行方式

```bash
go test ./...
```
