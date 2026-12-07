# batch66-go-game-dev-11

模块路径：`gsb/batch66-go-game-dev-11`
包名：`task`
实现文件：`reward_grade_scaler.go`
用例目录：`tests/`

## 题面

同一奖励编号只结算一次，重复提交不再折算、累加经验；成员经验只由阶差分段表与两次向下取整决定，归零段落到保底经验。

失败边界：新赛季经验结算连续对不上：同一奖励编号在队伍面板被领取两次，经验又被加了一遍；高阶角色带低阶角色打同一场时，队员经验忽高忽低，偶尔为零；队伍中途有人离线，平均强度阶仍按满编计算，整队系数被压低。

实现位置：模块 gsb/batch66-go-game-dev-11，文件 reward_grade_scaler.go，包名 task，核心类型 RewardGradeScaler。对外接口保持不变：NewRewardGradeScaler(cfg GradeScaleConfig) *RewardGradeScaler；Config() GradeScaleConfig；PercentFor(gap int) int；Settle(req RewardRequest) (RewardSettlement, error)；Preview(req RewardRequest) (RewardSettlement, error)；Lookup(rewardID string) (RewardSettlement, bool)；TotalExp(rewardID string) int；SettledIDs() []string；Stats() RewardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求：Tolerance 不小于零，BandWidth 为正，StepPercents 至少一段、每段在 1 到 100 之间且逐段严格递减，FloorExp 与 MaxMembers 为正；配置不合法时 Settle 与 Preview 返回 ErrInvalidConfig，且不写入结果。
② 请求要求：奖励编号非空、基准经验为正、来源强度阶不小于零；成员至少一名且不超过 MaxMembers，否则返回 ErrMemberBudget；席位号为正且不得重复，成员强度阶不小于零，否则返回 ErrInvalidRequest。
转换与判定：
③ PercentFor 按阶差取系数：阶差不超过 Tolerance 时为 100；超过后每 BandWidth 为一档，依次取 StepPercents 中对应档位的百分比；档位超过段数时为 0。成员强度阶高于来源时阶差按零处理。
④ 队伍平均阶只统计结算时在线成员，按成员强度阶求和后向下取整；无在线成员时返回 ErrNoOnlineMembers，不产生发放。
⑤ 第一次折算按来源阶与队伍平均阶求系数，第二次按来源阶与成员个人阶求系数；基准经验先乘第一次系数再乘第二次系数，每次乘法后立即向下取整，不四舍五入。
⑥ 两次折算中任一系数为 0，或折算结果小于保底经验时，该成员按保底经验发放；归零段仍发保底经验而不是零。
⑦ 离线成员不发放、不在发放列表，也不参与队伍平均阶；发放列表按席位号升序，同一席位只出现一次。
⑧ 同一奖励编号只结算一次；重复提交返回首次结果，不重新折算、不重复累加经验，也不增加统计计数。
⑨ Preview 使用与 Settle 相同的折算规则，但不记录结算、不占用奖励编号，也不改变任何统计。
终态、快照与统计：
⑩ Lookup 返回已结算结果与是否存在；TotalExp 返回该奖励编号的合计经验，未知编号返回零；SettledIDs 按首次结算顺序返回编号。
⑪ Stats 返回已结算数、发放笔数、保底发放笔数与拒绝数；被拒绝请求计入拒绝数但不产生结算。
⑫ 快照保留全部结算结果、编号顺序与统计计数；恢复后重复编号仍返回原结果，TotalExp 与 Stats 一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且状态不变。

验收口径：交回同一奖励编号重复提交前后的发放总数、在线与离线成员混合时的队伍平均阶，以及跨档位时的逐人经验。

硬约束：
- 并发/原子：队伍平均阶、两次系数与发放数量在同一临界区内一次确定，任一成员校验失败整单不发放。
- 快照/恢复：快照保留全部结算结果、编号顺序与统计计数，恢复后重复编号与统计一致，非法载荷返回 ErrBadSnapshot 且状态不变。
- 确定性/顺序：同一奖励编号只结算一次，成员按席位序发放，结果与并发提交顺序无关；系数只由阶差与分段表决定，任何调用顺序下一致。
- 上限/预算：单次结算成员数与分段数受配置上限约束，保底经验必须为正。

## 运行方式

```bash
go test ./...
```
