# batch66-go-game-dev-02

模块路径：`gsb/batch66-go-game-dev-02`
包名：`task`
实现文件：`buff_larceny_arbiter.go`
测试目录：`tests/`

## 题面

窃取必须把实例的来源与持有者原子地改为窃取者并按原到期帧继承剩余帧，同键同源只合并层数；免疫目标整次拒绝且不消耗技能次数。

失败边界：窃取增益后原持有者的增益没有消失，窃取者拿到的剩余时长被重置成满时长；同一目标重复提交窃取会重复扣除技能次数，带免疫的目标也被转走了增益。窃取者身上同键同源的实例还被叠成两条，结算时各自到期，原本只剩三帧的增益也被续回满时长。

实现位置：模块 `gsb/batch66-go-game-dev-02`，文件 `buff_larceny_arbiter.go`，包名 `task`，核心类型 `BuffLarcenyArbiter`。对外接口保持不变：NewBuffLarcenyArbiter(cfg LarcenyConfig) *BuffLarcenyArbiter；Config() LarcenyConfig；Frame() int；AdvanceTo(frame int) error；AddBuff(ownerID string, spec BuffSpec) (BuffInstance, error)；SetImmune(ownerID string, immune bool) error；Immune(ownerID string) bool；GrantCharges(stealerID string, n int) error；Charges(stealerID string) int；SweepExpired() int；Steal(req StealRequest) (StealResult, error)；StealBatch(reqs []StealRequest) ([]BatchOutcome, error)；BuffsOf(ownerID string) []BuffInstance；BuffOn(ownerID, key string) (BuffInstance, bool)；Stats() LarcenyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 帧号只增不减；请求帧早于当前帧返回 ErrFrameRegression，负帧、空窃取者、空目标、空请求编号或负距离返回 ErrInvalidRequest。
② AddBuff 要求持有者、键与来源非空，持续帧与层数为正；同一持有者、同一键、同一来源再次添加时只合并层数，层数不超过 MaxStacksPerBuff，不新增实例，也不刷新到期帧。
转换与判定：
③ 帧推进时自然到期对所有归属生效，包括带窃取免疫的目标；到期实例从持有者移除并计入统计，免疫只作用于窃取判定，不改变已有增益的到期帧。
④ 窃取只处理 Stealable 类别；Anchored 类别保持原归属，但请求仍算一次裁决并消耗一格技能次数。
⑤ 成功窃取把实例的来源与持有者改为窃取者，剩余帧按原到期帧继承，原持有者立即失去实例；归属改写与原持有者移除在同一步完成。
⑥ 窃取者已有同键同来源实例时合并层数而不是新增实例，合并后的层数受 MaxStacksPerBuff 限制，合并不刷新到期帧。
⑦ 剩余帧低于 MinInheritFrames 的实例转移后立即到期，不再挂到窃取者身上，但仍计一次成功窃取。
⑧ 目标带窃取免疫时整次请求返回 ErrStealImmune，原归属不变，技能次数不扣，冷却不推进。
⑨ 请求编号只裁决一次；重复提交返回 ErrDuplicateRequest，不扣技能次数，也不改变归属。
⑩ 每次进入裁决的请求消耗一格技能次数；技能次数不足返回 ErrNoCharges，冷却未结束返回 ErrCooldown，两种情况都不改变归属。
⑪ BuffKey 为空时按剩余帧升序、键升序、来源升序依次转移，最多 MaxTransfersPerRequest 条；BuffKey 非空时只处理该键，找不到也不是错误。
终态、快照与统计：
⑫ StealBatch 要求所有请求同一帧，按距离升序、目标标识升序、请求编号升序裁决，逐个返回结果，单个目标失败不影响其余目标；快照保留实例、归属、剩余帧、技能次数、冷却帧与已见请求编号，恢复后重复编号仍被拒绝，空载荷返回 ErrBadSnapshot 且原状态不变。

验收口径：验收需给出转移前后的归属与剩余帧对照、免疫拒绝时的技能次数，以及同帧批量裁决的距离顺序。

硬约束：
- 并发/原子：来源归属改写与原持有者移除必须原子完成，任一步失败两者都不改变。
- 确定性/顺序：同一请求编号只裁决一次，同帧多个目标按距离与标识全序处理。
- 上限/预算：单次转移条数、可继承剩余帧下限、技能次数与冷却帧都是硬限制，越界必须失败关闭。
- 快照/恢复：快照往返后归属、剩余帧、冷却与已见编号必须逐项一致，不读取系统时钟。

## 运行方式

```bash
go test ./...
```
