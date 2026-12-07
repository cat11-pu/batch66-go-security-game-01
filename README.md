# batch66-go-game-dev-13

模块路径：`gsb/batch66-go-game-dev-13`
包名：`task`
实现文件：`dungeon_checkpoint_ledger.go`
用例目录：`tests/`

## 题面

账本只承认已结算前缀之后的下一个分段，分段整段提交或整段不进入；回滚递增纪元并作废其后全部分段，聚合只按保留前缀重算。

失败边界：副本进度出现了三类互相矛盾的记录：已经提交的分段在回滚后又出现在聚合分数里；回滚之后用旧凭据提交下一段，序号正好接得上，进度被写进了旧纪元；同一段里的物品只写进去一半，分数却已经增加。

实现位置：模块 gsb/batch66-go-game-dev-13，文件 dungeon_checkpoint_ledger.go，包名 task，核心类型 DungeonCheckpointLedger。对外接口保持不变：NewDungeonCheckpointLedger(cfg LedgerConfig) *DungeonCheckpointLedger；Config() LedgerConfig；Epoch() int；SettledPrefix() int；IssueToken(segmentNo int) (SegmentToken, error)；Stage(draft SegmentDraft) (SegmentRecord, error)；Commit(segmentNo int, token SegmentToken) (CommitResult, error)；Rollback(checkpoint int) (Aggregate, error)；Reenter() (Aggregate, error)；Aggregate() Aggregate；Segment(segmentNo int) (SegmentRecord, bool)；Segments() []SegmentRecord；Stats() LedgerStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求：MaxItemsPerSegment 为正，否则签发、暂存、提交与回滚都返回 ErrInvalidConfig；初始纪元为一，已结算前缀为零。
② IssueToken 只接受已结算前缀加一的分段号；跳号、倒序或零号返回 ErrOutOfOrder，签发结果绑定当前纪元与分段号。
③ Stage 要求令牌纪元等于当前纪元，否则返回 ErrEpochStale；分段号必须是前缀加一，否则返回 ErrOutOfOrder；暂存不允许跨越未提交分段。
④ 分段草稿要求分数增量不小于零、物品不超过 MaxItemsPerSegment 且标识非空、段内物品不重复；违反返回 ErrInvalidRequest、ErrItemBudget 或 ErrItemConflict，整段不进入账本。
转换与判定：
⑤ 分段物品与已结算前缀中的物品冲突时整段拒绝，分数、物品、旗标与下一个分段号都不变。
⑥ 同一分段号重复暂存返回首次暂存记录，不覆盖内容，也不增加暂存计数。
⑦ Commit 只接受已暂存且令牌匹配的分段；未暂存返回 ErrSegmentNotStaged，分段号不匹配返回 ErrOutOfOrder，纪元不匹配返回 ErrEpochStale。
⑧ 提交时分数、物品与旗标作为一个整体写入；旗标按首次出现顺序去重；提交成功后已结算前缀推进一段，聚合结果随之更新。
⑨ 同一纪元内重复提交同一分段返回首次提交结果，Replayed 为真，分数不重复累加；回滚后保留下来的前缀分段不得再次提交，返回 ErrAlreadySettled。
终态、快照与统计：
⑩ Rollback 只接受零到已结算前缀之间的检查点；负数返回 ErrInvalidRequest，超过前缀返回 ErrCheckpointAhead；回滚把纪元加一、作废检查点之后的全部暂存与已提交分段，并按保留前缀从头重算分数、物品与旗标，不能逐段反向扣减。
⑪ 回滚后运行进入暂停，Reenter 才恢复；未回滚时重入返回 ErrNoRollback。重入后从已结算前缀的下一段继续，旧纪元令牌一律判为纪元过期。
⑫ 快照必须保留纪元、已结算前缀、保留分段、聚合与计数；恢复后重复提交、回滚和重入的行为与恢复前一致；空载荷或非法载荷返回 ErrBadSnapshot 且状态不变。

验收口径：验收时交回回滚到第一段后的聚合分数与物品、旧纪元令牌提交的返回结果，以及分段内物品与前缀冲突时的整段拒绝证据。

硬约束：
- 并发/原子：一个分段的分数、物品与旗标要么一起进入账本要么都不进入，不得留下半段变更。
- 快照/恢复：快照保留纪元、已结算前缀、保留分段、聚合与计数，恢复后重复提交、回滚与重入的行为与恢复前一致，非法载荷返回 ErrBadSnapshot 且状态不变。
- 幂等/顺序：分段只能按已结算前缀加一提交，重复提交返回首次结果，回滚保留的前缀分段不再记账。
- 纪元/确定性：回滚递增纪元并作废其后的全部分段，旧纪元令牌不得再改动账本或聚合；聚合只由保留前缀重算，同一分段序列在任何回滚次数下结果一致。

## 运行方式

```bash
go test ./...
```
