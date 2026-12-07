# batch66-go-game-dev-05

模块路径：`gsb/batch66-go-game-dev-05`
包名：`task`
实现文件：`persuasion_stance_arbiter.go`
测试目录：`tests/`

## 题面

说服论点必须按当前立场裁决推进、倒退或保持，并在同一步内原子扣减耐心；同一论点一次说服只用一次，耐心或论点耗尽即锁定且立场不再变化。

失败边界：同一论点在一次说服里被反复提交，每次都扣耐心并推进立场；耐心耗尽后还能继续推进；中途退出再进入，已用论点仍然被禁止，耐心消耗却也保留了下来。锁定之后，立场仍会因为迟到的提交继续上升，统计里也把被拒绝的论点算成了有效推进；快照恢复后，已用论点集合又与当前立场对不上。

实现位置：模块 `gsb/batch66-go-game-dev-05`，文件 `persuasion_stance_arbiter.go`，包名 `task`，核心类型 `PersuasionStanceArbiter`。对外接口保持不变：NewPersuasionStanceArbiter(cfg PersuasionConfig) *PersuasionStanceArbiter；Config() PersuasionConfig；Active() bool；Closed() bool；Stance() int；Patience() int；ArgumentsLeft() int；UsedArguments() []string；Begin(targetID string) (SessionInfo, error)；SubmitArgument(req ArgumentRequest) (ArgumentOutcome, error)；Exit() (ExitReport, error)；Stats() PersuasionStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Begin 要求目标标识非空且当前没有进行中的说服；重复开始返回 ErrSessionActive；开始时立场取该目标保留的档级，耐心取满值，已用论点清空，可用论点个数为 MaxArguments。
② 未开始会话时提交论点或退出返回 ErrNoSession；已达成或已锁定的说服再提交返回 ErrSessionClosed。
③ 提交要求请求编号、论点标识与类型非空，否则 ErrInvalidRequest；请求编号只裁决一次，重复返回 ErrDuplicateRequest。
转换与判定：
④ 同一论点在一次说服中只能使用一次；重复提交返回 ErrArgumentUsed，不扣耐心也不改变立场。
⑤ 按当前立场查规则：类型在推进列表则立场升一档，在倒退列表则降一档，其余保持；没有匹配规则时也按保持处理，升降都受 MinStance 与 MaxStance 限制。
⑥ 立场变化与耐心扣减在同一步完成；按结果分别扣 CostAdvance、CostRegress 或 CostHold，耐心不低于 0，任一步失败两者都不写入。
⑦ 立场达到 TargetStance 立即达成并锁定本次说服，Success 为 true；之后提交返回 ErrSessionClosed。
⑧ 耐心扣到 0 立即锁定并记为失败；锁定后立场不再变化，后续提交返回 ErrSessionClosed，统计只累加一次失败，后续提交不再改变任何计数。
⑨ 单次可用论点达到 MaxArguments 仍未达成时锁定并记为失败；达到上限后提交返回 ErrArgumentBudget。
⑩ 论点类型与当前立场不匹配时只扣耐心、不改变立场档。
终态、快照与统计：
⑪ 中途退出保留立场档但不保留耐心消耗，已用论点在退出后重置，可与上一次重复。
⑫ 快照保留进行中的目标、立场、耐心、已用论点、请求编号、各目标保留立场与统计；恢复后重复论点与重复编号仍被拒绝，可用论点个数从已用集合重新计算，空载荷返回 ErrBadSnapshot 且原状态不变。

验收口径：验收需给出每次论点后的立场与耐心变化、耐心耗尽时的锁定结论，以及同一论点重复提交的拒绝结果，并说明退出后保留的立场档如何参与下一次开始。

硬约束：
- 并发/原子：立场变化与耐心扣减必须原子完成，任一步失败两者都不改变。
- 确定性/顺序：同一论点与同一请求编号都只结算一次，同帧多个论点按提交序裁决；所有计数只由提交序决定，不读取系统时钟。
- 上限/预算：立场档级数、耐心上限与单次可用论点个数都是硬限制，越界必须失败关闭。
- 快照/恢复：快照往返后立场、耐心与已用论点必须逐项一致。

## 运行方式

```bash
go test ./...
```
