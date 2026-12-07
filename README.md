# batch66-go-game-other-03

模块路径：`gsb/batch66-go-game-other-03`
包名：`task`
实现文件：`emote_wheel_warden.go`
用例目录：`tests/`

## 题面

同一表情在一位玩家的轮盘上只能占一个槽位，绑定迁移与目标槽位替换在同一步完成；发送按表情类别独立冷却并受屏蔽约束，轮盘配置按代际整体提交、失败即回到上一代。

失败边界：对战中的快捷表情轮盘最近出现三类问题：同一个表情被同时放进两个槽位，玩家在一局里能连续触发两次；一段表情被屏蔽之后槽位被清空，解除屏蔽也无法恢复原来的位置；同一位玩家在极短时间内按下多个槽位，同类别表情绕过了冷却，不同类别之间又互相拖慢。轮盘布局在提交失败时只应用了一半，槽位数缩小后越界的绑定仍留在内存里，这些现象让轮盘在实战中既不稳定也不好预测。

实现位置：模块 `gsb/batch66-go-game-other-03`，文件 `emote_wheel_warden.go`，包名 `task`，核心类型 `EmoteWheelWarden`。对外接口保持不变：NewEmoteWheelWarden(cfg WheelConfig) *EmoteWheelWarden；Config() WheelConfig；Bind(playerID string, slot int, emoteID, category string) error；Unbind(playerID string, slot int) error；LookupSlot(playerID string, slot int) (WheelBinding, bool)；Bindings(playerID string) []WheelBinding；Block(playerID, emoteID string) error；Unblock(playerID, emoteID string) error；IsBlocked(playerID, emoteID string) bool；Send(playerID string, slot int, frame int64) (EmoteSendResult, error)；SendBatch(playerID string, slots []int, frame int64) ([]EmoteSendResult, error)；CooldownRemaining(playerID string, slot int, frame int64) (int64, error)；SubmitConfig(generation int, cfg WheelConfig) error；ConfigGeneration() int；RetainedGenerations() int；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() WheelStats。

落地规则：
初始与登记：
① 槽位下标必须在 0 到 SlotCount 减一之间，玩家、表情与类别标识都不能为空或只含空白，否则分别返回 ErrSlotRange 与 ErrInvalidRequest。
② 同一表情在一位玩家的轮盘上只能占一个槽位；绑定到新槽位会解除旧槽位，绑定到已占槽位会替换原表情，两步必须在同一次操作里生效。
③ 解除绑定只对已有绑定的槽位生效，空槽位返回 ErrSlotEmpty。
转换与判定：
④ 发送按槽位取表情；槽位为空返回 ErrSlotEmpty，帧号不得倒退，倒退返回 ErrFrameOrder。
⑤ 同类别表情共享冷却：首次发送成功后，冷却帧数内再次发送返回 ErrCooldown；被拒绝的发送不延长冷却。
⑥ 冷却按类别独立计时，不同类别互不拖慢；同一类别在不同槽位之间也共享冷却。
⑦ 屏蔽只影响发送，不释放槽位；被屏蔽的表情发送返回 ErrEmoteBlocked，解除屏蔽后恢复。
⑧ 批量发送按槽位升序处理，遇到第一个拒绝立即停止并返回已处理结果与错误。
⑨ 轮盘布局按代际整体提交，代号必须大于当前代号，否则返回 ErrStaleGeneration。
⑩ 提交的槽位数必须在 1 到 12 之间，冷却帧数不得为负；任一校验失败整代配置都不生效。
⑪ 提交成功后保留最近若干代配置，槽位数缩小时超出新槽位范围的绑定一并解除。
终态、快照与统计：
⑫ 快照保留布局、代号、绑定、屏蔽标记、冷却时钟与累计统计；恢复后冷却剩余按原时钟继续计算，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收需给出同一表情在两个槽位之间的迁移结果、屏蔽前后发送的返回，以及一次代号提交后的槽位数与保留代数。

硬约束：
- 原子性：槽位绑定与旧绑定解除、目标槽位替换必须在同一步完成，不能出现同一表情占两个槽位的中间状态。
- 幂等/顺序：批量发送严格按槽位升序推进，同帧同类别只允许第一次通过。
- 上限/预算：槽位数、冷却帧数与代际保留数各有硬上限，越界配置整代拒绝。

## 运行方式

```bash
go test ./...
```
