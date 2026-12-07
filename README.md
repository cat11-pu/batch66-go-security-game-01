# batch66-go-game-dev-01

模块路径：`gsb/batch66-go-game-dev-01`
包名：`task`
实现文件：`dodge_iframe_warden.go`
测试目录：`tests/`

## 题面

翻滚起手必须在同一逻辑帧内原子完成耐力扣减与无敌窗口开启，窗口长度与消耗由起手前的连闪计数决定；收招段不得再次起手，窗口内受击只记录命中不结算伤害。

失败边界：一名角色的翻滚在无敌窗口内仍被扣血，连续翻滚的耐力消耗和窗口长度也对不上：第二段翻滚的无敌帧没有缩短，收招阶段还能再次起手，耐力见底时反而进入了收招。同样的请求编号在连续两帧重复提交时还会被当成两次有效翻滚，窗口与扣减各叠加一次。

实现位置：模块 `gsb/batch66-go-game-dev-01`，文件 `dodge_iframe_warden.go`，包名 `task`，核心类型 `DodgeIframeWarden`。对外接口保持不变：NewDodgeIframeWarden(cfg DodgeConfig) *DodgeIframeWarden；Config() DodgeConfig；Frame() int；AdvanceTo(frame int) error；BeginRoll(req RollRequest) (RollResult, error)；ApplyHit(hit HitEvent) (HitOutcome, error)；State() RollState；CurrentIframe() (IframeWindow, bool)；Stamina() int；Health() int；ChainCount() int；SetControlled(controlled bool) error；HitLog() []HitEvent；Stats() DodgeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 帧号只增不减；请求帧早于当前帧返回 ErrFrameRegression，负帧、空请求编号或空命中编号返回 ErrInvalidRequest。
② 翻滚在请求帧统一裁决：先推进到该帧，再依次检查控制状态、当前阶段、连闪上限与耐力；被控制返回 ErrControlled，处在无敌窗口或收招段返回 ErrRollBusy。
③ 成功翻滚一次性扣减耐力，消耗为 BaseCost 加起手前连闪计数乘以 ChainCostStep；扣减后不得低于 StaminaFloor，否则返回 ErrNoStamina，耐力、连闪与阶段都不改变。
④ 无敌窗口从起手帧开始，长度为 BaseIframeFrames 减去起手前连闪计数乘以 ChainIframeStep，且不得短于 MinIframeFrames。
⑤ 连闪计数在成功翻滚时加一；起手前已达到 MaxChain 时返回 ErrChainLimit，不扣耐力也不开窗口。
转换与判定：
⑥ 无敌窗口结束后进入 RecoveryFrames 帧的收招段，收招段内翻滚返回 ErrRollBusy；收招段结束后回到待机，帧号恰好等于终点时即视为结束。
⑦ 待机满 ResetFrames 帧没有新的成功翻滚时连闪计数清零；收招段不计入这段间隔，同一次间隔只清零一次。
⑧ 无敌窗口内的受击不结算伤害但仍写入命中记录；窗口外的受击按伤害扣减生命，生命最低为 0，所有命中都按到达顺序进入记录。
⑨ 同一请求编号只有首次成功生效；重复提交返回 ErrDuplicateRequest，不重复扣耐力也不重复开窗口。
⑩ SetControlled(true) 会中断进行中的翻滚并回到待机，已扣耐力不返还；被控制期间翻滚请求返回 ErrControlled，解除后可以重新起手。
终态、快照与统计：
⑪ 快照保留帧号、生命、耐力、连闪计数、窗口区间、收招终点、控制标记、已见请求编号与命中记录；恢复后同一请求编号仍视为重复。空载荷或无法识别的内容返回 ErrBadSnapshot 且原状态不变。

验收口径：验收需给出连续翻滚的耐力消耗与窗口长度对照、无敌窗口内外的受击记录差异，以及快照恢复后的连闪计数与重复请求结论，并说明收招段为何不能并入连闪复位的间隔。

硬约束：
- 并发/原子：耐力扣减与无敌窗口开启必须原子完成，任一步失败两者都不改变。
- 确定性/顺序：同一请求编号只生效一次，同帧多个请求按提交序裁决；所有计数都以逻辑帧为准，不读取系统时钟，也不依赖提交顺序之外的随机因素。
- 上限/预算：连闪次数、无敌窗口最短帧与耐力下限都是硬限制，越界必须失败关闭。
- 快照/恢复：快照往返后窗口、收招终点与连闪计数必须逐帧一致。

## 运行方式

```bash
go test ./...
```
