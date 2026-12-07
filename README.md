# batch66-go-game-dev-18

模块路径：`gsb/batch66-go-game-dev-18`
包名：`task`
实现文件：`focus_fire_coordinator.go`
用例目录：`tests/`

## 题面

小队始终只有一枚集火令牌并绑定唯一当前目标；只有持牌者能在同一步改写目标、代际与冷却，成员攻击非集火目标不获得加成；持牌者阵亡移交令牌时保留当前目标。

失败边界：一支小队已经锁定集火目标，副手在持牌者不知情时发起切换，目标当场被改掉，成员随后按新目标吃到加成；持牌者阵亡后令牌移交给了下一名成员，目标却被重新挑选；切换刚发生的一帧内目标失效，目标又回退到上一次的对象，加成层数被重复计算。

实现位置：模块 `gsb/batch66-go-game-dev-18`，文件 `focus_fire_coordinator.go`，包名 `task`，核心类型 `FocusFireCoordinator`，负责成员加入序、集火令牌归属、目标锁定与切换、伤害结算、阵亡移交与状态快照。对外接口保持不变：NewFocusFireCoordinator(cfg FocusConfig) *FocusFireCoordinator；Config() FocusConfig；Join(squadID, memberID string) (int, error)；Leave(squadID, memberID string) error；LockTarget(squadID, memberID, targetID string) error；SwitchTarget(squadID, memberID, targetID string) error；RecordAttack(squadID, memberID, targetID string, baseDamage int) (AttackResult, error)；MarkDead(squadID, memberID string) (Handover, error)；InvalidateTarget(squadID, targetID string) error；Tick(frames int) error；FocusState(squadID string) (FocusSnapshot, error)；Stats() FocusStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Join 要求小队与成员标识非空，首次加入建立小队并返回从 1 开始的加入序；重复加入返回原加入序且不重复占位；成员数超过 MaxMembers 返回 ErrMemberBudget。
② 令牌由加入序最小的在场成员持有；成员离开或阵亡后，若其持有令牌，按加入序移交给下一位在场成员。
转换与判定：
③ LockTarget 只有持牌者可调用，非持牌者返回 ErrNotHolder；目标标识为空返回 ErrInvalidRequest；已有目标时再次锁定返回 ErrTargetLocked；锁定成功后目标代际为 1。
④ SwitchTarget 只有持牌者可调用，无目标时返回 ErrNoTarget；冷却未结束时返回 ErrSwitchCooldown；切换到当前目标视为幂等成功，不递增代际也不重置冷却。
⑤ 成功的切换在同一步改写目标、代际与冷却并清空加成层数；同帧多个切换请求只有最先进入冷却的那一个生效，其余返回 ErrSwitchCooldown。
⑥ RecordAttack 要求攻击者属于该小队，否则返回 ErrUnknownMember；基础伤害不得为负，否则返回 ErrInvalidRequest。
⑦ 命中当前集火目标的攻击获得集火加成，层数按次递增且不超过 MaxBonusStacks；不命中集火目标的攻击正常结算伤害但不获得加成。
⑧ Tick 推进内部帧号并递减切换冷却，冷却不会低于零；负数帧数返回 ErrInvalidRequest。
⑨ MarkDead 移除成员；阵亡者是持牌者时，令牌按加入序移交给下一位成员并保留当前目标，不重新挑选目标；小队无人时清空令牌与目标。
⑩ InvalidateTarget 只在目标标识与当前目标一致时清空目标与加成层数，令牌与冷却保持不变，不回退到任何历史目标。
终态、快照与统计：
⑪ FocusState 返回持牌者、当前目标、代际、剩余冷却、加成层数、成员加入序与帧号；Stats 返回小队数、成员数、已锁定小队数、移交次数、切换次数与攻击次数。
⑫ 快照必须保留成员加入序、令牌归属、目标、代际、冷却、层数与帧号；恢复后冷却与代际必须从原值继续，不能重新发放已用过的代际；Restore 拒绝空载荷与无法识别的载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时的上限参数。

验收口径：验收时给出非持牌者切换被拒后的目标与代际、持牌者阵亡后的新持牌者与保留目标，以及加成层数达到上限后的结算层数。

硬约束：
- 并发/原子：令牌移交与目标改写在同一步完成。
- 确定性/顺序：同一切换请求只生效一次，同帧多请求按代际与冷却裁决。
- 上限/预算：切换冷却帧、加成层数与成员数都有硬上限。

## 运行方式

```bash
go test ./...
```
