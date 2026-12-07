# batch66-go-game-dev-20

模块路径：`gsb/batch66-go-game-dev-20`
包名：`task`
实现文件：`replay_identity_exporter.go`
用例目录：`tests/`

## 题面

每份导出按玩家登记生成一次性替换映射，改写回放内全部玩家引用；映射只对该份导出有效且不写回原回放；引用不完整时整次拒绝，重复导出开启新映射代际。

失败边界：一份回放导出后，聊天记录里仍然出现玩家原名，击杀归属的两处玩家标识互相对不上；同一份回放被重复导出时复用了上一次的替换映射，第二次替换名与第一次相同；某个玩家没有登记替换名，导出把空串写进聊天署名，录像里出现无名行。

实现位置：模块 `gsb/batch66-go-game-dev-20`，文件 `replay_identity_exporter.go`，包名 `task`，核心类型 `ReplayIdentityExporter`，负责玩家登记、替换名登记、回放摄入、映射生成、引用改写、完整性校验与导出快照。对外接口保持不变：NewReplayIdentityExporter(cfg ExportConfig) *ReplayIdentityExporter；Config() ExportConfig；RegisterAlias(playerID, alias string) error；IngestReplay(replayID string, players []string, events []ReplayEvent) error；Export(replayID, requestID string) (ExportResult, error)；Mapping(requestID string) ([]MappingEntry, bool)；AliasOf(requestID, playerID string) (string, bool)；ReplayOf(replayID string) (ReplayRecord, bool)；Stats() ExportStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① RegisterAlias 要求玩家标识与替换名非空，替换名字符数不得超过 MaxAliasLen，超长返回 ErrAliasTooLong；重复登记同一玩家视为更新，后续导出用最新替换名。
② IngestReplay 要求回放标识非空、玩家列表非空且无重复、事件类别只允许 chat 与 kill；玩家数超过 MaxMappingEntries 返回 ErrMappingBudget，事件数超过 MaxEvents 返回 ErrEventBudget。
③ 同一回放标识重复摄入返回 ErrReplayExists 且不覆盖记录；摄入后原记录玩家顺序与事件内容保持摄入时样子。
转换与判定：
④ Export 要求回放存在且请求编号非空；请求编号存在且指向同一回放时返回完全相同结果，不新建映射；已用于另一回放时返回 ErrRequestConflict。
⑤ 每次导出按玩家标识全序建立替换映射：已登记替换名的玩家用替换名，未登记玩家用默认匿名并在映射中占位。
⑥ 改写覆盖整份回放全部引用：聊天署名作者、击杀事件发起者与承受者都必须使用同一映射替换名，同一玩家不得在不同位置出现不同写法。
⑦ 导出前校验引用完整性：事件发起者或承受者不在玩家列表中时整次拒绝并返回 ErrUnmappedIdentity，不产出结果，不占用请求编号。
⑧ 映射只对本次导出有效，不写回原回放；原记录玩家标识与事件内容导出后保持原样。
⑨ 同一回放以不同请求编号再导出时生成新映射代际，代际号递增，不复用上一份映射；文件编号由回放标识与代际号唯一确定。
终态、快照与统计：
⑩ Export 成功后 Mapping 按玩家标识升序返回本次导出映射条目，AliasOf 返回单个玩家的替换名；不存在的请求编号返回 false。
⑪ ReplayOf 返回原始回放的玩家、事件与已导出次数；Stats 返回回放数、玩家数、替换名数、导出次数与拒绝次数。
⑫ 快照保留替换名登记、回放记录、请求编号到结果对应关系与每份回放代际计数；恢复后同一请求编号不得产出第二份结果，不同请求编号须从恢复后代际继续递增；Restore 拒绝空载荷与不可识别载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时上限参数。

验收口径：给出同一请求编号两次导出的文件编号、存在未映射引用时的拒绝计数，以及导出后映射条目的排序结果。

硬约束：
- 并发/原子：映射建立与引用改写在同一步提交。
- 确定性/顺序：同一导出请求编号只产出一份结果，映射按玩家标识全序。
- 上限/预算：单份导出的映射条目数、替换名长度与导出事件数都有硬上限。

## 运行方式

```bash
go test ./...
```
