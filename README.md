# batch66-go-safety-sys-10

模块路径：`gsb/batch66-go-safety-sys-10`
包名：`task`
实现文件：`fs_freeze_admission.go`
用例目录：`tests/`

## 题面

冻结态下的写入准入必须按冻结代际与嵌套计数裁决：冻结后新写入只能在入口挂起，已进入的写入允许提交，解冻必须按到达次序释放，任何偏差都不得越过冻结边界。

失败边界：冻结期间，新写入没有在入口停住：有的失败，有的越过冻结提交；解冻时挂起写入没有按到达次序继续，后面的先落地；嵌套冻结只解冻一层就解除隔离。

实现位置：模块 `gsb/batch66-go-safety-sys-10`，文件 `fs_freeze_admission.go`，包名 `task`，核心类型 `FsFreezeAdmission`。对外接口保持不变：NewFsFreezeAdmission(cfg FreezeConfig) *FsFreezeAdmission；Config() FreezeConfig；RegisterFS(fsID string) error；BeginWrite(fsID, writeID string) (Admission, error)；FinishWrite(fsID, writeID string) error；CancelWrite(fsID, writeID string) error；Freeze(fsID string) (int, error)；Thaw(fsID string, generation int) ([]string, error)；State(fsID string) (FreezeState, error)；Pending(fsID string) ([]string, error)；InFlight(fsID string) ([]string, error)；Mount(fsID, mountID string) error；Stats() FreezeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 文件系统标识必须非空，重复登记返回 ErrFSExists；未知文件系统的状态、待处理序列、写入、冻结、解冻与挂载请求返回 ErrFSNotFound。
② 活动态下 BeginWrite 立即准入，返回 Admitted 为真、Parked 为假，序号单调递增并进入进行中集合；写入标识为空返回 ErrInvalidRequest，重复写入标识返回 ErrWriteExists。
③ 冻结中与已冻结状态下 BeginWrite 必须在入口挂起，返回 nil、Admitted 为假、Parked 为真，带到达序号与冻结代际；挂起写入不进入进行中集合。

转换与判定：
④ FinishWrite 只接受进行中的写入；对挂起写入返回 ErrWriteNotAdmitted；对未知或已完成的写入返回 ErrWriteNotFound；完成后从进行中集合移除。
⑤ Freeze 每次调用增加嵌套计数并分配新的冻结代际；没有进行中写入时直接进入已冻结，有进行中写入时进入冻结中；重复 Freeze 只能加深嵌套，不得提前释放任何写入。
⑥ 冻结中状态下最后一个进行中写入提交时，文件系统转入已冻结；冻结完成与这次提交按同一序列点界定，之前进入的写入允许完成，之后到达的只能挂起。
⑦ Thaw 必须携带一个尚未退出的冻结代际；代际不存在、已退出或不属于当前文件系统时返回 ErrStaleGeneration，状态与计数都不变化，计数不得为负。
⑧ 嵌套计数未归零时 Thaw 只减少计数，文件系统保持已冻结，不得释放挂起写入；只有计数归零才真正解冻。
⑨ 计数归零时先进入解冻中再回到活动态，挂起写入按到达次序释放并转为进行中，返回序列必须与挂起序列一致，不重复也不遗漏。
⑩ 冻结期间被取消的挂起写入不得执行，也不得出现在解冻释放序列中；已进入进行中的写入不能按挂起写入取消。
⑪ 只有活动态允许 Mount 新挂载；非活动态都返回 ErrFilesystemFrozen；同一挂载重复登记返回 ErrMountExists，挂载标识为空返回 ErrInvalidRequest。

终态、快照与统计：
⑫ 快照保留嵌套计数、未退出的冻结代际、挂起次序、进行中集合、挂载与计数器；恢复后状态与统计一致；Stats 返回文件系统、冻结、解冻、挂起、进行中、已释放、已取消与挂载计数；Restore 拒绝空载荷与无法识别载荷并返回 ErrBadSnapshot，拒绝时状态不变。

验收口径：验收需给出冻结前后进行中写入的提交序列、嵌套解冻时每一层计数与释放结果，以及解冻释放顺序与挂起到达顺序的逐项对照。

硬约束：
- 并发/原子：冻结完成与最后一个进行中写入提交以同一序列点界定，不得出现已提交但仍可准入的中间态。
- 快照/恢复：快照覆盖计数与挂起次序，恢复后不得重新置为冻结。
- 确定性/顺序：解冻释放严格按到达次序，取消的写入不得插队。
- 计数/上限：嵌套计数归零前不得解冻，任何 Thaw 都不得把计数减成负数或跨代扣减。

## 运行方式

```bash
go test ./...
```
