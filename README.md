# batch66-go-game-dev-16

模块路径：`gsb/batch66-go-game-dev-16`
包名：`task`
实现文件：`field_delta_replicator.go`
用例目录：`tests/`

## 题面

同一字段同帧多次写入只保留最终值；打包顺序与预算裁决在任何调用顺序下稳定，超预算部分顺延而非丢失；确认只清标记不改值，未确认字段始终按最新值重发。

失败边界：同一帧内同一个字段被连续写入三次，接收方却按三次独立变更收到三份值；一次带宽不足的发送之后，后续字段下一帧凭空消失，接收方永远停在旧值；已经确认过的字段又被重新打包，确认基线还比发送记录更早。玩家移动表现为位置抖动、血量回跳，且越久越明显。

实现位置：模块 `gsb/batch66-go-game-dev-16`，文件 `field_delta_replicator.go`，包名 `task`，核心类型 `FieldDeltaReplicator`，负责实体登记、字段写入合并、按帧打包、确认清理与状态快照。对外接口保持不变：NewFieldDeltaReplicator(cfg DeltaConfig) *FieldDeltaReplicator；Config() DeltaConfig；RegisterEntity(entityID string, priority int, fieldIDs []string) error；Write(entityID, fieldID string, value int64) error；PackFrame(frame uint64) (DeltaFrame, error)；Acknowledge(entityID string, baseline uint64) error；DestroyEntity(entityID string) error；PendingFields(entityID string) ([]FieldValue, error)；Stats() DeltaStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 实体与字段标识都必须非空，字段列表非空且不重复；重复登记同一实体返回 ErrEntityExists；字段数超过 MaxFieldsPerEntity 返回 ErrFieldBudget，且登记不留下任何实体。
② 字段打包顺序固定为登记顺序，实体顺序固定为优先级数值升序，同优先级按实体标识字典序；相同登记与写入在任何调用顺序下得到相同帧内容。
转换与判定：
③ Write 对同一字段多次写入只保留最后值；写入未知实体返回 ErrEntityUnknown，写入未登记字段返回 ErrFieldUnknown，均不得产生变更标记。
④ 写入必须同时完成取值覆盖与变更标记，不得出现值已更新而标记未置位的中间状态；并发写入同一字段后读到必须是某一次完整写入的值。
⑤ PackFrame 只打包变更状态字段，取当前最新值；帧号必须严格大于上一已打包帧号，否则返回 ErrFrameOrder 且不改变任何状态。
⑥ 每个入帧实体计 EntityCost，每个字段计 FieldCost，总开销不得超过 FrameBudget；放不下的实体整体跳过并计入 Skipped，放不下的后续字段保持变更状态，后续帧继续打包。
⑦ Acknowledge 以基线帧号为界，只清除发送帧号不大于基线且发送后未被再次写入的字段标记；基线大于最近打包帧号返回 ErrAckUnknown。
⑧ 确认只清除标记，不改变字段值；已确认字段再次写入后重入变更状态；未确认字段再次打包取当前最新值，而非首次发送值。
⑨ DestroyEntity 移除实体登记信息与全部字段，变更字段整体丢弃，不再占用后续帧预算；再次销毁或写入已销毁实体返回 ErrEntityUnknown。
终态、快照与统计：
⑩ PendingFields 按登记顺序返回仍属变更状态的字段；Stats 返回实体数、字段数、变更字段数、待确认字段数、已销毁实体数与打包帧数、累计字节数。
⑪ 快照保留登记顺序、优先级、字段值、变更标记、发送帧号与上一打包帧号；恢复后帧号从原值继续递增，不得回到零或重发已确认字段。
⑫ Restore 拒绝空载荷与不可识别载荷，返回 ErrBadSnapshot 且现有内容不变；Config 返回构造时预算参数。

验收口径：给出同一字段三次写入后的打包条目、预算不足那一帧的 Skipped 计数，以及确认前后变更字段数的差值。

硬约束：
- 并发/原子：写入与变更标记在同一步原子完成。
- 确定性/顺序：同一字段只保留最终值，打包按优先级与登记顺序稳定输出。
- 上限/预算：单帧字节预算、单实体字段数与同一实体未确认字段数都有硬上限，超限顺延不丢弃。

## 运行方式

```bash
go test ./...
```
