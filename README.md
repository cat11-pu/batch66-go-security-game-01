# batch66-go-game-dev-12

模块路径：`gsb/batch66-go-game-dev-12`
包名：`task`
实现文件：`opponent_avoid_registry.go`
用例目录：`tests/`

## 题面

回避名单只排除仍在活动期内且未被挤出的对手；等待放宽每次只解除一条，并按到期帧与名单序号选择，同一对局编号只入榜一次。

失败边界：匹配服务上线后，最近对局过的对手仍反复被排进同一局：名单里的对手在匹配成功后再次相遇，玩家连续几局撞到同一个高战力对手；长时间等待后回避整批失效，一次匹配把整份名单全部解除；名单超出预算后，被挤出的对手仍在被回避，候选池越缩越小。

实现位置：模块 gsb/batch66-go-game-dev-12，文件 opponent_avoid_registry.go，包名 task，核心类型 OpponentAvoidRegistry。对外接口保持不变：NewOpponentAvoidRegistry(cfg AvoidConfig) *OpponentAvoidRegistry；Config() AvoidConfig；RecordMatch(match MatchRecord) (AvoidEntry, error)；Entry(opponentID string) (AvoidEntry, bool)；Entries() []AvoidEntry；BeginSearch(searchID string, frame int) (SearchState, error)；Relax(searchID string, frame int) (AvoidEntry, error)；Filter(candidateIDs []string) (FilterResult, error)；EndSearch(searchID string) error；Stats() AvoidStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求：ListBudget 为正，RelaxAfter 不小于零，RelaxStep 为正；配置不合法时入榜、开始等待与放宽都返回 ErrInvalidConfig，不改变名单。
② 入榜要求：对局编号与对手标识非空，结束帧不小于零，回避帧数为正；不合法返回 ErrInvalidRequest，并计入拒绝数。
③ 同一对局编号只入榜一次；重复提交返回首次入榜条目，不新增条目、不改变到期帧，也不重复占用预算。
④ 条目到期帧等于结束帧加回避帧数；新对手按入榜顺序取得递增的名单序号，Entry 与 Entries 都按序号升序返回。
⑤ 同一对手多局只保留最近一次到期帧，条目沿用首次入榜的序号，不重新排到队尾。
⑥ 名单条目数受 ListBudget 约束；达到预算后再入榜新对手时，挤掉序号最小的条目并释放名额；被挤出的条目即使未到期也不再回避。
转换与判定：
⑦ BeginSearch 要求等待编号非空、帧不小于零；同一等待编号只登记一次，重复登记返回首次开始帧，不重置已放宽次数。
⑧ 等待帧数未达到 RelaxAfter 时调用 Relax 返回 ErrRelaxTooEarly，名单保持不变。
⑨ Relax 每次只解除一条，按到期帧升序选择，到期帧相同按名单序号升序；最早条目尚未到期时返回 ErrRelaxNotDue，不得提前解除。
⑩ 两次放宽之间至少间隔 RelaxStep 帧；未到间隔返回 ErrRelaxTooEarly。名单已空时返回 ErrNoAvoidEntries。
⑪ Filter 按输入顺序返回 allowed 与 excluded，活动条目进入 excluded；已解除或被挤出的对手不再被排除；候选标识为空返回 ErrInvalidRequest。
终态、快照与统计：
⑫ EndSearch 只结束已登记的等待，重复结束返回 ErrSearchNotFound；Stats 返回入榜数、挤出数、解除数、拒绝数与活动条目数；快照必须保留条目、序号、等待状态与计数，非法载荷返回 ErrBadSnapshot 且状态不变。

验收口径：验收时交回名单满时的挤出顺序与剩余条目、放宽前后被排除的候选数量，以及同一对局编号重复提交后的入榜次数。

硬约束：
- 并发/原子：入榜记录、到期帧与预算挤出在同一步完成，校验失败不留下半条记录。
- 快照/恢复：快照保留条目、序号、等待状态与计数，恢复后重复入榜、放宽与过滤的行为与恢复前一致，非法载荷返回 ErrBadSnapshot 且状态不变。
- 确定性/顺序：同一对局编号只入榜一次，放宽按到期帧与名单序号排序，结果与并发提交顺序无关；到期帧只由结束帧与回避帧数决定，同一输入在任何调用顺序下一致。
- 上限/预算：名单条目数与单次放宽条数受上限约束，超出即失败关闭。

## 运行方式

```bash
go test ./...
```
