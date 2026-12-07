# batch66-go-game-dev-07

模块路径：`gsb/batch66-go-game-dev-07`
包名：`task`
实现文件：`consumable_batch_arbiter.go`
用例目录：`tests/`

## 题面

一次使用按份逐份结算，每份独立推进冷却与效果层数；同一请求编号只裁决一次，中断时未用份数原样退回。

失败边界：消耗品在连续使用后出现两套互相对不上的计数：一次点用五份，效果层数只涨了三层，背包里剩下的两份却不见了；有的玩家在冷却尚未走完时继续点用，层数照涨；同一请求编号被重复提交后，第一次返回三层，第二次返回两层。

实现位置：模块 `gsb/batch66-go-game-dev-07`，文件 `consumable_batch_arbiter.go`，包名 `task`，核心类型 `ConsumableBatchArbiter`。对外接口保持不变：NewConsumableBatchArbiter(cfg ConsumableConfig) *ConsumableBatchArbiter；Config() ConsumableConfig；SetFrame(frame int) error；Frame() int；RegisterConsumable(consumableID, effectID string) error；SetImmune(effectID string, immune bool) error；Use(requestID, consumableID string, count int, seq int64) (UseResult, error)；Result(requestID string) (UseResult, bool)；Stacks(effectID string) int；CooldownUntil(consumableID string) int；Stats() ConsumableStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 消耗品标识与效果标识都必须非空；同一消耗品只能登记一次，重复登记返回 ErrConsumableExists，未知消耗品返回 ErrConsumableNotFound。
② 使用份数必须为正且不超过 MaxUnitsPerUse；超出返回 ErrUnitBudget，本次一份都不结算，层数与冷却都不变。
③ 帧号只能前进：SetFrame 接受非负且不小于当前帧的值，回退返回 ErrFrameRegression，负数返回 ErrInvalidFrame。
转换与判定：
④ 同一帧内提交序号必须严格递增；不大于同帧已结算序号的请求返回 ErrOrderViolation，且不消耗任何份、不登记结果；帧号变化后序号重新开始。
⑤ 逐份结算：每份把效果层数加一，并把该消耗品的冷却截止帧在当前值上推进 CooldownFramesPerUnit 帧；每份留下一条结算记录，记录序号从 1 开始。
⑥ 当前帧小于冷却截止帧时使用返回 ErrCooling，不结算任何份；到达截止帧的那一帧可以继续使用。
⑦ 效果层数受 MaxEffectStacks 限制；只能结算放得下的份数，放不下的份数与之后所有份数原样退回，并标记为中断。
⑧ 效果被标记免疫时，命中免疫的那一份不消耗、不推进冷却、不增加层数，立即中断，该份与其余份数一起退回。
终态、快照与统计：
⑨ 退回的份数原样保留，不折算成层数、冷却或其他效果；结果的申请份数等于已结算、退回与免疫拒绝份数之和。
⑩ 同一请求编号只结算一次；重复提交返回首次结果并在统计中记一次重放；同一编号换消耗品或换份数返回 ErrRequestConflict，不覆盖首次结果。
⑪ 已完成请求的结果不可再被改写；Result 只按请求编号查询，未知编号返回不存在。
⑫ 快照保留帧号、各效果层数、各消耗品冷却截止帧、免疫标记、已完成结果与同帧提交序号水位；恢复后冷却与序号水位从原值继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：验收要交出一次多份使用被层数上限截断后的结算与退回份数、同一请求重复提交前后的消耗总量，以及恢复前后冷却截止帧的对照。

硬约束：
- 并发/原子：每份消耗与效果写入必须在同一步完成，不能出现份数已扣而层数未加的中间态。
- 快照/恢复：帧号、冷却截止帧、层数与已完成结果必须随快照往返，恢复后不得回到旧值。
- 确定性/顺序：同一请求编号只裁决一次，同帧内的请求按提交序号从小到大结算。
- 上限/预算：单次份数、效果层数与每份冷却帧都按配置硬性封顶，超限一律失败关闭。

## 运行方式

```bash
go test ./...
```
