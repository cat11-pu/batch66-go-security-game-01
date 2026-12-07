# batch66-go-game-dev-06

模块路径：`gsb/batch66-go-game-dev-06`
包名：`task`
实现文件：`party_quest_contribution.go`
用例目录：`tests/`

## 题面

共享进度与个人贡献须同步推进，事件编号只裁决一次；离队贡献冻结，再入队另起新段，结算按贡献排序分档。

失败边界：组队任务在交付时暴露了两类对不上的数字：界面显示队伍共享进度早已满足要求，每名玩家的贡献却只记了最后一次上报；有玩家中途离队后，队伍继续推进时他的贡献仍在增长；重新入队后又多出一段新贡献，结算时两段金额互相覆盖。

实现位置：模块 `gsb/batch66-go-game-dev-06`，文件 `party_quest_contribution.go`，包名 `task`，核心类型 `PartyQuestContribution`。对外接口保持不变：NewPartyQuestContribution(cfg QuestConfig) *PartyQuestContribution；Config() QuestConfig；AcceptQuest(questID, partyID string, required int) error；JoinMember(questID, memberID string) error；LeaveMember(questID, memberID string) error；ReportEvent(questID, memberID, eventID string, amount int) (QuestProgress, error)；Contribution(questID, memberID string) (MemberContribution, bool)；State(questID string) (QuestState, bool)；Settle(questID string) ([]MemberContribution, error)；Abandon(questID string) ([]MemberContribution, error)；Stats() QuestStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 任务标识、队伍标识与玩家标识都必须非空，需求进度必须为正；同一任务标识只能接取一次，重复接取返回 ErrQuestExists，未知任务返回 ErrQuestNotFound。
② 只有进行中的任务可以入队；重复加入视为成功且不新增贡献段；已离开的玩家重新加入时另起新的贡献段，段号递增。
③ 单名玩家在单个任务中的贡献段数受 MaxSegmentsPerMember 限制；再入队会超出上限时返回 ErrSegmentBudget，玩家保持离队状态且不写入新段。
转换与判定：
④ 上报事件要求玩家当前在队、事件编号非空、数量为正；玩家不在队返回 ErrMemberNotJoined，其余非法输入返回 ErrInvalidRequest。
⑤ 同一事件编号在整个模块内只生效一次；重复上报返回该任务当前进度且不推进、不记账，换了队伍或换了任务再报同一编号也按重复处理。
⑥ 每次上报把有效推进量同时写入共享进度与上报者的个人贡献，两者在同一步完成；进度达到需求后任务转为可交付，之后再上报返回 ErrQuestDeliverable 且状态不变。
⑦ 单名玩家的累计贡献受 MaxContributionPerMember 限制；本次上报会让总额超限时返回 ErrContributionBudget，共享进度与个人贡献都不变。
⑧ 离队后该玩家的贡献冻结，不再随队伍推进增长，也不再参与推进过程中的阈值判定；结算时仍按其冻结时的总贡献对照奖励阈值；离队玩家再上报返回 ErrMemberNotJoined，已完成的上报不会回滚。
终态、快照与统计：
⑨ 可交付任务只能结算一次；Settle 返回全部玩家（含已离队者）的结果，按总贡献从高到低、同贡献按玩家标识升序排列，并把任务转为已结算。
⑩ 奖励按 RewardLayers 的阈值确定层级，未达到最低阈值的玩家保留总贡献与参与记录但层级为零；重复结算返回 ErrQuestSettled。
⑪ Abandon 对进行中或可交付任务整队结算并转为已结算，返回值与 Settle 同序；已结算任务再放弃返回 ErrQuestSettled。
⑫ 快照保留配置、任务状态、共享进度、各玩家各段贡献、冻结标记与已用事件编号；恢复后事件去重仍然生效，段号、进度与配置从原值继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：验收要给出重复事件前后的共享进度、离队玩家在队伍继续推进后的贡献总额，以及快照恢复前后的段号对照。

硬约束：
- 并发/原子：共享进度推进与个人贡献写入必须在同一步完成，不能出现进度已加而贡献未记的中间态。
- 快照/恢复：快照往返后段号、冻结标记与去重记录必须保持一致。
- 确定性/顺序：同一事件编号只裁决一次，个人贡献按事件首次到达的先后记账。
- 上限/预算：贡献段数、单玩家贡献与奖励层级都按配置硬性封顶，超限一律失败关闭。

## 运行方式

```bash
go test ./...
```
