# batch66-go-game-dev-10

模块路径：`gsb/batch66-go-game-dev-10`
包名：`task`
实现文件：`smart_loot_weigher.go`
用例目录：`tests/`

## 题面

掉落生成按队伍职业与护甲缺口加权、对已持有同条目递减，权重不低于下限；生成开始时固定构成快照，同一生成编号只出一次结果。

失败边界：掉落生成在换队伍后出现了三种偏差：队伍里明明缺布甲，生成结果仍反复出同一件已有板甲；一名队友连拿三件同一戒指后，该类别的其他条目权重也被一起压低；生成编号重复提交时，第一次出四件，第二次却按新队伍重新抽了一遍。

实现位置：模块 `gsb/batch66-go-game-dev-10`，文件 `smart_loot_weigher.go`，包名 `task`，核心类型 `SmartLootWeigher`。对外接口保持不变：NewSmartLootWeigher(cfg LootConfig) *SmartLootWeigher；Config() LootConfig；RegisterEntry(entry LootEntry) error；SetParty(partyID string, players []PartyPlayer) error；WeightTable(partyID string) ([]WeightSnapshot, error)；Acquire(partyID, entryID string) error；HeldCount(partyID, entryID string) int；Roll(rollID, partyID string) (RollResult, error)；Result(rollID string) (RollResult, bool)；Stats() LootStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 条目标识、职业、护甲类型都必须非空，基础权重必须为正；重复条目返回 ErrEntryExists，未知条目返回 ErrEntryNotFound。
② 队伍标识非空，队友的玩家标识、职业与护甲类型都必须非空，同一队伍内玩家标识不能重复；非法输入返回 ErrInvalidRequest。
③ SetParty 覆盖该队伍的构成，已有持有计数与生成记录不受影响；未知队伍在查询或生成时返回 ErrPartyNotFound。
转换与判定：
④ WeightTable 按条目标识升序返回有效权重：基础权重加缺口加权，减重复递减，最终不低于 MinWeight。
⑤ 缺口按当前的队伍构成统计：没有任何队友使用该护甲类型时加一档，没有任何队友属于该职业时加一档，两者可叠加。
⑥ 队伍已持有同一条目时，每持有一件下调一档，最多下调 DuplicateSteps 档；下调后低于下限的按下限计。
⑦ 已持有递减只作用于被持有的那个条目本身，不扩散到同职业或同护甲类型的其他条目。
⑧ Roll 要求队伍存在且池非空；按有效权重从高到低、同权重按条目标识升序取前 ItemsPerRoll 条，池中条目不足时全部取出。
⑨ 每次生成开始时固定队伍构成快照，生成记录保留该快照；此后队伍构成变化只影响下一次生成，不追改已生成结果。
⑩ 同一生成编号只出一次结果；重复请求返回首次结果并记一次重放，同一编号换队伍返回 ErrRollConflict。
⑪ 生成结果中的条目互不重复；结果同时记录本次每条条目的有效权重。
终态、快照与统计：
⑫ 快照保留条目、队伍构成、持有计数与全部生成记录（含构成快照）；恢复后重复生成编号仍返回原结果；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：验收要交出缺护甲类型时的权重上调结果、重复生成编号的首次结果，以及快照恢复前后的权重表对照。

硬约束：
- 并发/原子：权重快照与抽取结果必须在同一步写入，不能出现结果已出而权重未固定的中间态。
- 快照/恢复：条目、队伍构成、持有计数与生成记录必须随快照往返，恢复后不得丢失。
- 确定性/顺序：同一生成编号只出一次结果，同权重条目按条目标识全序排列。
- 上限/预算：单次生成条目数、单条目权重下限与重复递减档数都按配置硬性封顶，超限一律失败关闭。

## 运行方式

```bash
go test ./...
```
