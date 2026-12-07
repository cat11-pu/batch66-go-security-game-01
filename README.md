# batch66-go-safety-net-10

模块路径：`gsb/batch66-go-safety-net-10`
包名：`task`
实现文件：`sack_block_budget.go`
用例目录：`tests/`

## 题面

选择性确认块表只有整表通过边界、排序、重叠、去重与数量预算核验才能参与重传判断；任何一块不可信即整表丢弃，已接受表与重传范围不得被拒绝的块表改变。

失败边界：一个连接的选择性确认块表在解析后被直接用于重传判断：两个重叠块没有让整表作废，重复块被当成新的覆盖字节累加，块数远超预算的表也被接受，重传范围被错误放大，发送速率骤降。另一侧在接收窗口右界推进时，解析中的块仍按旧窗口判定，越界块进入了表；这套核验是发送端的防护策略，块表只要有一部分不可信，整张表就不能参与重传判断。

实现位置：模块 `gsb/batch66-go-safety-net-10`，文件 `sack_block_budget.go`，包名 `task`，核心类型 `SackBlockBudget`。对外接口保持不变：NewSackBlockBudget(cfg SackConfig) *SackBlockBudget；Config() SackConfig；SetWindow(left, right uint64) error；Window() (uint64, uint64, bool)；Normalize(blocks []SackBlock) ([]SackBlock, error)；Parse(blocks []SackBlock) ([]SackBlock, error)；Validate(blocks []SackBlock) (SackVerdict, error)；Accept(blocks []SackBlock) (SackVerdict, error)；Table() SackTable；RetransmitRanges() []SackBlock；Stats() SackStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① SetWindow 要求左界小于右界，否则返回 ErrInvalidWindow；未设置窗口时 Parse、Validate 与 Accept 都返回 ErrNoWindow；设置新窗口会清空已接受块表并把版本归零。
转换与判定：
② 每个块的左界必须小于右界，否则返回 ErrInvalidBlock；左界不得小于窗口左界，右界不得大于窗口右界，否则返回 ErrBlockOutOfWindow。
③ Parse 先按左界升序排序；相邻块（前块右界等于后块左界）合并为一个块；重叠块（前块右界大于后块左界）返回 ErrOverlap 并丢弃整表。
④ 完全相同的重复块不重复计入覆盖字节，并按重复确认单独计数；计数不参与覆盖预算，也不得让整表作废。
⑤ 去重并合并后的块数超过 MaxBlocks 返回 ErrBlockBudget；覆盖字节总数超过 MaxCovered 返回 ErrCoverBudget；超限时立即停止并丢弃整表。
⑥ Accept 只有在校验全部通过后才发布新块表并把版本加一；任何失败都保留上一张已接受块表与版本，版本不得回退。
⑦ 空块表是合法输入，接受后覆盖字节为零，不得触发任何重传范围；不得因为块表为空而拒绝。
⑧ 接收窗口右界推进时必须先建立新快照再解析；解析过程中不得混用新旧窗口边界，已接受的表必须整体属于同一窗口。
⑨ RetransmitRanges 返回窗口内未被已接受块覆盖的区间，按左界升序且互不重叠；尚无已接受块表时返回整个窗口。
终态、快照与统计：
⑩ 被拒绝的块表不得改变 RetransmitRanges，也不得计入接受计数；Stats 返回接受次数、拒绝次数、当前块数与当前覆盖字节。
⑪ 快照保留窗口、已接受块表、版本与计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时现有窗口与块表不变。
⑫ 并发 Accept 必须串行化：同一块表被多次提交时版本逐次递增，最终块表必须是某一次完整提交的结果，不得出现半张表。

验收口径：验收要核对重叠块整表被丢弃后的重传范围、块数超预算时接受计数是否变化，以及并发提交后版本与块表的比对结果。

硬约束：
- 确定性/顺序：每块边界必须落在同一接收窗口内，块按左界升序且互不重叠，重叠或越界即整表丢弃。
- 上限/预算：块数与覆盖字节都受登记上限约束，超限立即失败关闭。
- 原子：被拒绝的表不得改变已接受表、版本与重传范围。
- 快照/恢复：窗口、块表、版本与计数必须随快照往返，恢复后的重传范围必须与恢复前一致。

## 运行方式

```bash
go test ./...
```
