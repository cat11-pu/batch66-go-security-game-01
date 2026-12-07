# batch66-go-safety-vuln-08

模块路径：`gsb/batch66-go-safety-vuln-08`
包名：`task`
实现文件：`tmp_reaper_identity_guard.go`
用例目录：`tests/`

## 题面

清理只处理身份、归属与年龄都符合登记条件的条目，删除前核对设备号与 inode，任何身份变化都放弃该条目而不触碰替换者。

失败边界：临时目录的清理审计在两次运行中出现了不一致：一次把已经被替换掉的目录当成候选并删除，替换者因此消失；另一次跟随符号链接删到了链接指向的内容；还有一次把仍在使用的条目挪走，使用方拿到的句柄指向了不存在的名字。候选集合在同一目录快照上两次也不相同，回收名冲突时条目去向没有记录。

实现位置：模块 `gsb/batch66-go-safety-vuln-08`，文件 `tmp_reaper_identity_guard.go`，包名 `task`，核心类型 `TmpReaperIdentityGuard`。数据模型：FsEntry 含 Name、Dev、Ino、Owner、ChangeAt、Symlink、Target、Open 与 Size；ReaperConfig 含 Pattern、Owner、MinAge、MaxEntries 与 ReclaimSuffix；ReapPlan 含候选顺序与快照条目；ReapResult 含 Deleted、Reclaimed、Skipped 与 LinksOnly。对外接口保持不变：NewTmpReaperIdentityGuard(cfg ReaperConfig) *TmpReaperIdentityGuard；Config() ReaperConfig；SetNow(now time.Time)；Plan(entries []FsEntry) (ReapPlan, error)；Apply(plan ReapPlan, current []FsEntry) (ReapResult, error)；Reap(entries []FsEntry) (ReapResult, error)；ReclaimName(name string) string；Stats() ReapStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 候选只来自名字匹配登记模式且归属等于清理者的条目；模式为空或长度超过六十四、归属为空、回收后缀为空时 Plan 返回 ErrInvalidConfig。
② 年龄按条目最后状态变化时间计算，当前时刻减去该时间未达到 MinAge 的条目不进入候选；达到或超过阈值的才处理。
③ 仍被打开的条目不进入候选，也不参与后续删除。
转换与判定：
④ 候选按名字升序排列；单轮最多处理 MaxEntries 个条目，非正表示不限制，超出部分留在下一轮，候选集合在同一快照与同一时刻下必须完全一致。
⑤ Apply 按计划中的候选顺序逐个处理，并在同一次判断中核对当前条目的设备号与 inode；条目已不在当前列表则跳过，当前已打开则跳过，身份与计划不一致则跳过且不删除替换者。
⑥ 归属在核对时已改变的条目同样跳过；跳过项写入 Skipped 并带上原因，计数只增加一次。
⑦ 符号链接只删除链接本身，记入 LinksOnly，绝不跟随 Target，也不因为目标名字匹配而处理目标。
⑧ 删除分两步：先改名为名字加回收后缀，改名成功才算回收，再删除；改名目标已被占用时跳过该条目并记入 Skipped，不覆盖既有名字。
⑨ Reap 等于对同一份条目列表执行一次 Plan 与 Apply，返回的 Deleted、Reclaimed 与 Skipped 顺序与候选顺序一致。
⑩ 硬链接使 inode 仍被其他名字引用时，只处理当前名字，不触碰其他名字；年龄恰好等于阈值时按达到阈值处理。
终态、快照与统计：
⑪ 统计只反映最近一轮：Scanned 为输入条目数，Candidates 为计划候选数，Deleted 为实际删除数，Skipped 为跳过数，Open 为因打开而排除的候选数。
⑫ 快照保留当前时刻、配置与最近一轮统计；恢复后的 ReclaimName 结果不变；Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：需要给出身份核对后被替换条目的跳过原因、符号链接条目的处理结果，以及回收名被占用时该条目的去向。

硬约束：
- 并发/原子：身份核对与改名在同一序列点判定，身份变化即跳过，不删除替换者。
- 确定性/顺序：同一目录快照与同一时刻重复计划得到相同的候选集合与相同顺序。
- 上限/预算：单轮条目数与名字模式长度都有上限。
- 隔离：符号链接只处理链接本身，目标内容不在处理范围内。

## 运行方式

```bash
go test ./...
```
