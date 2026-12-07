# batch66-go-game-other-02

模块路径：`gsb/batch66-go-game-other-02`
包名：`task`
实现文件：`event_calendar_arbiter.go`
用例目录：`tests/`

## 题面

活动排期按绝对时刻归并窗口，同类型活动在重叠窗口内的占用受预算约束、写入与占用同步完成；预告与起止只在边界帧单向切换，同一排期编号只生效一次。

失败边界：赛季活动入口在跨时区合服之后出现排期错乱：同一个活动在本地时间看起来没有重叠，按绝对时刻却已经和另外两场同类型活动撞在一起；有的活动在开始之后仍被取消，已经发放的预告被清空；还有的活动在开始前一帧才开放预告，结束时又多停留了一帧。运营无法判断某场活动到底该在哪个时刻开放、又在哪个时刻关闭。排查发现，排期表按本地日期切分窗口，重叠预算只在写入时检查一次，预告开关与起止切换各自计时，重复提交的排期编号还会生成第二条记录。

实现位置：模块 `gsb/batch66-go-game-other-02`，文件 `event_calendar_arbiter.go`，包名 `task`，核心类型 `EventCalendarArbiter`。对外接口保持不变：NewEventCalendarArbiter(cfg CalendarConfig) *EventCalendarArbiter；Config() CalendarConfig；SetNow(now time.Time)；Schedule(req EventRequest) (EventSchedule, error)；Cancel(id string) (EventSchedule, error)；Tick() []EventTransition；Lookup(id string) (EventSchedule, bool)；LocalTime(id string) (time.Time, error)；OverlapAt(eventType string, at time.Time) int；ActiveAt(at time.Time) []EventSchedule；SetPreviewFrames(frames int) error；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() CalendarStats；Reset() error。

落地规则：
初始与登记：
① 排期编号与活动类型不能为空或只含空白，结束时刻必须晚于开始时刻，单场时长不超过 MaxDuration，否则 Schedule 返回 ErrInvalidRequest。
② 时区偏移必须在合法范围内；排期按绝对时刻归并，偏移只用于本地时间展示，不改变窗口长度。
③ 同一排期编号只生效一次：重复提交返回首次排期，不新增记录，也不重新占用重叠预算。
转换与判定：
④ 同类型活动在窗口重叠时受 MaxOverlapPerType 约束；超出预算时拒绝新排期，已有活动原样保留，不截断旧活动。
⑤ 预算只按同类型统计，不同类型互不影响；已取消的活动不再占用预算。
⑥ 预告在开始前固定帧数开放，帧长取自配置；预告起点等于开始时刻减去预告帧数乘帧长。
⑦ 状态只向前推进：未开始到预告、预告到进行中、进行中到已结束；同一时刻重复推进不产生新的迁移。
⑧ 开始与结束都在边界帧一次性切换：当前时刻到达开始时刻即转进行中，到达结束时刻即转已结束。
⑨ 取消只对尚未开始的活动生效；已取消的活动再次取消返回 ErrEventCancelled，已开始或已结束的活动取消返回 ErrEventStarted。
⑩ Tick 按排期编号升序返回本次发生的迁移，迁移记录起始状态、目标状态与发生时刻；没有变化时返回空。
终态、快照与统计：
⑪ 快照保留活动窗口、预告帧数、当前状态、当前时刻与累计迁移数；恢复后状态与预算占用不变，后续推进从原有状态继续。
⑫ Restore 只接受本模块写出的快照；空载荷或无法识别的载荷返回 ErrBadSnapshot，现有排期与统计保持不变。

验收口径：验收需给出两场同类型活动在重叠预算边缘的排期结论、一次预告到进行中的边界迁移，以及取消后的预算占用变化。

硬约束：
- 原子性：排期写入与重叠预算占用在同一步完成，超预算不得留下半条记录。
- 幂等/顺序：同一排期编号只生效一次，边界切换按绝对时刻且只向前。
- 上限/预算：同类型重叠数、预告帧数与单场时长各有硬上限。

## 运行方式

```bash
go test ./...
```
