# batch66-go-game-dev-19

模块路径：`gsb/batch66-go-game-dev-19`
包名：`task`
实现文件：`chapter_replay_arbiter.go`
用例目录：`tests/`

## 题面

每章重玩用独立上下文并从检查点载入，主线重玩期间只读；退出时只把标记为可带回的条目按上限合并回主线，其余变更全部丢弃；同一章节只允许一个上下文。

失败边界：重玩某一章时，玩家在重玩里获得的货币被直接写进了主线，退出后主线数值凭空增加；重玩中完成的任务把主线任务状态覆盖，原本已完成的主线任务被改回未完成；中途放弃重玩后，背包里多出了只在重玩中出现过的收藏品。

实现位置：模块 `gsb/batch66-go-game-dev-19`，文件 `chapter_replay_arbiter.go`，包名 `task`，核心类型 `ChapterReplayArbiter`，负责重玩上下文创建、检查点载入、重玩期变更隔离、可带回清单与结算合并。对外接口保持不变：NewChapterReplayArbiter(cfg ReplayConfig, mainline MainlineState) *ChapterReplayArbiter；Config() ReplayConfig；StartReplay(chapterID string, checkpoint ReplayCheckpoint) (ReplayView, error)；ApplyRank(chapterID string, delta int) error；ApplyCurrency(chapterID string, delta int) error；ApplyQuest(chapterID, questID string) error；MarkCarryBack(chapterID, itemID string, count int) error；SettleReplay(chapterID string) (Settlement, error)；AbandonReplay(chapterID string) error；Tick(frames int) int；MainlineState() MainlineState；ContextOf(chapterID string) (ReplayView, bool)；Stats() ReplayStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① StartReplay 要求章节标识非空、检查点中的段位与货币不为负；同一章节已有上下文时直接返回既有视图，不新建第二份上下文；不同章节各自独立，互不影响。
② 上下文创建与检查点载入在同一步完成：新上下文的段位、货币与任务集合来自检查点，进入后立即可读，不存在只建了一半的上下文。
转换与判定：
③ ApplyRank、ApplyCurrency 与 ApplyQuest 只写入对应章节的上下文；章节没有活动上下文时返回 ErrNoReplay；段位或货币变更后不得为负，否则返回 ErrInvalidRequest；任务标识不得为空。
④ 主线在重玩期间保持只读：重玩中的段位、货币与任务变更不写回主线，主线视图在结算或放弃之前保持进入时的取值。
⑤ MarkCarryBack 要求条目标识非空、数量为正；同一章节的去重条目数超过 MaxCarryItems 返回 ErrCarryBudget；重复标记同一条目视为成功并保留首次数量。
⑥ SettleReplay 只合并被标记为可带回的条目，每个条目按 MaxCarryPerItem 截断后累加到主线收藏；未标记的变更整体丢弃，不折算成货币或其他条目。
⑦ 结算后上下文被移除，再次结算返回 ErrNoReplay；重复结算不得二次累加；相同条目的合并次数与截断结果必须稳定。
⑧ AbandonReplay 直接丢弃上下文并移除，不产生任何合并；随后再次放弃返回 ErrNoReplay。
⑨ Tick 推进所有上下文的保留帧数，超过 RetentionFrames 的上下文自动过期并返回过期数量；过期上下文不再可结算，也不出现在 ContextOf 中。
终态、快照与统计：
⑩ MainlineState 返回主线的段位、货币、任务与收藏副本；ContextOf 返回上下文当前段位、货币、任务、可带回条目与保留帧数；Stats 返回活动上下文数、过期数、结算数、放弃数、可带回条目数与合并条目数。
⑪ 快照必须保留主线全部字段、各章节上下文的检查点来源、变更、可带回清单与保留帧数；恢复后的章节不得因旧上下文仍在而合并两次，同一章节仍然只允许一个上下文。
⑫ Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限参数。

验收口径：验收时给出重玩中变更货币后的主线视图、退出时被截断的条目与合并数量，以及放弃重玩后的上下文数量。

硬约束：
- 并发/原子：上下文创建与检查点载入在同一步完成。
- 确定性/顺序：同一章节只允许一个上下文，重复开启返回既有上下文。
- 上限/预算：单次可带回条目数、单条目合并上限与上下文保留帧数都有硬上限。

## 运行方式

```bash
go test ./...
```
