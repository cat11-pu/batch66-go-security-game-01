# batch66-go-game-dev-03

模块路径：`gsb/batch66-go-game-dev-03`
包名：`task`
实现文件：`charge_stage_warden.go`
测试目录：`tests/`

## 题面

蓄力读数必须按逻辑帧累积，越过阈值即向上取一阶并锁定该阶最低效果，越过 OverchargeCap 后按固定速率回落且阶段随之下调；释放只按释放帧所在阶结算。

失败边界：蓄力条越过三阶后仍按最高阶结算，松开技能时读数已经回落却打出满效果；取消蓄力时能量被全额返还，蓄力期间的移动速度也没有随阶段下降。还有人发现同一个释放编号重复提交会结算两次，第二次把已经清空的读数又按一阶放了出去。

实现位置：模块 `gsb/batch66-go-game-dev-03`，文件 `charge_stage_warden.go`，包名 `task`，核心类型 `ChargeStageWarden`。对外接口保持不变：NewChargeStageWarden(cfg ChargeConfig) *ChargeStageWarden；Config() ChargeConfig；Frame() int；BeginCharge(req ChargeRequest) (ChargeProgress, error)；AdvanceTo(frame int) (ChargeProgress, error)；Release(req ReleaseRequest) (ReleaseResult, error)；Cancel(req CancelRequest) (CancelResult, error)；SetControlled(controlled bool) error；State() ChargeState；Stage() int；Reading() int；ChargedFrames() int；Speed() int；Energy() int；Stats() ChargeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 帧号只增不减；请求帧早于当前帧返回 ErrFrameRegression，负帧或空请求编号返回 ErrInvalidRequest。
② BeginCharge 要求当前待机、未被控制且能量不少于 ReleaseCost；已有蓄力返回 ErrChargeActive，被控制返回 ErrControlled，能量不足返回 ErrLowEnergy 且不开始蓄力。
③ 开始蓄力时一次性扣减 ReleaseCost，读数从 0 开始，已蓄帧数为 0，阶段为 0；请求帧晚于当前帧时先推进到该帧再开始。
转换与判定：
④ 每推进一个逻辑帧，读数增加 ChargePerFrame；读数越过某阶阈值时阶段提升到该阶并锁定该阶最低效果，一次推进可跨多阶但只取最高达到的阶。
⑤ 阶段提升与最低效果锁定在同一步完成；阶段只由当前读数与阈值表决定，效果取该阶在 Effects 中的值。
⑥ 读数达到 OverchargeCap 后不再增加，改为每帧减少 FallPerFrame，最低到 0；阶段随读数下调，过蓄回落后释放按回落到的阶结算，不按历史最高阶。
⑦ 已蓄帧数达到 MaxChargeFrames 后停止累积，读数保持不变；超过上限的帧不产生额外读数，也不触发过蓄回落。
⑧ 移动速度按当前阶段取 StageSpeeds 对应值，阶段 0 取 BaseSpeed；阶段提升或下调后速度同帧生效。
⑨ Release 在请求帧结算，效果取释放时所在阶的最低效果，清空读数、已蓄帧数与阶段并回到待机；待机时释放返回 ErrNoCharge。
⑩ 同一释放请求编号只结算一次，重复返回 ErrDuplicateRequest 且不改变能量；同一帧的释放与取消按请求序裁决，先到者生效。
⑪ Cancel 只对进行中的蓄力生效；取消后回到待机，已蓄帧数与阶段清零，不产生效果；取消返还按已蓄帧数比例向下取整，只返还 ReleaseCost 的一部分，待机时取消返回 ErrNoCharge。
终态、快照与统计：
⑫ 蓄力期间被控制只中断蓄力，不返还已消耗能量；快照保留帧号、能量、读数、已蓄帧数、阶段、锁定效果、控制标记与已见请求编号，恢复后继续推进必须与原状态一致，空载荷返回 ErrBadSnapshot。

验收口径：验收需给出逐帧读数与阶段对照、过蓄回落后的释放阶与效果，以及取消时的返还数额。

硬约束：
- 并发/原子：阶段提升与最低效果锁定必须原子完成，任一步失败两者都不改变。
- 确定性/顺序：同一释放请求编号只结算一次，同帧释放与取消按请求序裁决。
- 上限/预算：最高蓄力阶、单次蓄力最大帧数与取消返还比例都是硬限制，越界必须失败关闭。
- 快照/恢复：快照往返后读数、阶段与已蓄帧数必须逐帧一致，所有推进只认逻辑帧。

## 运行方式

```bash
go test ./...
```
