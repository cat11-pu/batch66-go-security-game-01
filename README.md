# batch66-go-game-dev-09

模块路径：`gsb/batch66-go-game-dev-09`
包名：`task`
实现文件：`runeword_sequencer.go`
用例目录：`tests/`

## 题面

装备按孔位序号记录符文，只有孔序与模板逐位一致才激活；词条写入与参与孔位锁定同步完成，取出任一参与符文立即移除整条词条并解锁其余孔位。

失败边界：符文之语在镶嵌时出现了错配：玩家按相反的孔序放入两枚符文，装备上却出现了完整词条；取出一个并未参与词条的孔位，整条词条却消失了；同一条已激活的孔序被重复提交后，词条被写了两遍，锁定孔位也多出一份。

实现位置：模块 `gsb/batch66-go-game-dev-09`，文件 `runeword_sequencer.go`，包名 `task`，核心类型 `RunewordSequencer`。对外接口保持不变：NewRunewordSequencer(cfg RuneConfig) *RunewordSequencer；Config() RuneConfig；RegisterTemplate(tpl RunewordTemplate) error；CreateEquipment(itemID string, sockets int) error；SocketRune(itemID string, socketIndex int, runeID string) error；RemoveRune(itemID string, socketIndex int) (RemovalResult, error)；Activate(itemID string) (Activation, error)；ActiveWord(itemID string) (Activation, bool)；Equipment(itemID string) (EquipmentState, bool)；Sockets(itemID string) ([]SocketState, error)；Stats() RuneStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 符文之语标识、词条与符文序列都必须非空；序列长度至少两枚且不超过 MaxSocketsPerItem，超过返回 ErrTemplateTooLong；重复标识返回 ErrTemplateExists。
② 装备标识非空，孔位数至少为 1 且不超过 MaxSocketsPerItem；重复装备返回 ErrItemExists，未知装备返回 ErrItemNotFound。
转换与判定：
③ 镶嵌要求孔位序号落在 1 到孔位数之间、符文标识非空；孔位已有符文返回 ErrSocketOccupied，孔位已锁定返回 ErrSocketLocked。
④ 激活时把已镶嵌符文按孔位序号升序排成序列，只有序列与某条模板逐位相同且长度一致才匹配；空序列或长度不足返回 ErrNoMatch。
⑤ 模板按登记顺序比对，单次激活最多比对 MaxMatchAttempts 条；预算内没有匹配返回 ErrNoMatch，已镶嵌符文保持原样。
⑥ 匹配成功后，词条写入装备与参与孔位锁定在同一步完成；参与孔位就是当时持有匹配序列的孔位，激活记录保存词条、孔位与词条内容。
⑦ 同一装备同时只允许一条符文之语；已有激活词条时再次提交直接返回既有激活结果，不重复写入、不改变锁定。
⑧ 取出非参与孔位的符文只移除该符文，已激活词条与其余锁定保持不变。
⑨ 取出任一参与孔位的符文会立即移除整条词条，并把其余参与孔位解锁；被取出的孔位变为空孔。
⑩ 移除操作要求孔位有符文，空孔返回 ErrSocketEmpty；孔位序号越界返回 ErrSocketIndex，未知装备返回 ErrItemNotFound。
⑪ 空孔、单枚符文或顺序不符都不会写入词条；被拒绝的激活不改变孔位、锁定与激活记录。
终态、快照与统计：
⑫ 快照保留模板顺序、各装备孔位与符文、锁定标记、激活记录与比对次数；恢复后再次取出参与符文仍能正确移除词条；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：验收要交出逆序镶嵌时的激活结论、取出参与符文后的词条与孔位锁定状态，以及快照恢复前后的锁定孔位对照。

硬约束：
- 并发/原子：词条写入与参与孔位锁定必须在同一步完成，不能出现词条已写而孔位未锁的中间态。
- 快照/恢复：模板顺序、孔位符文、锁定标记与激活记录必须随快照往返，恢复后不得丢失。
- 确定性/顺序：同一孔序重复提交只返回既有结果，模板按登记顺序、孔位按序号升序比对。
- 上限/预算：单装备孔位数、单次比对模板数与激活词条数都有硬上限，超限一律失败关闭。

## 运行方式

```bash
go test ./...
```
