# batch66-go-safety-sys-02

模块路径：`gsb/batch66-go-safety-sys-02`
包名：`task`
实现文件：`mount_stack_visibility.go`
用例目录：`tests/`

## 题面

同一路径上的挂载构成栈，解析只认栈顶层；栈顶层弹出后下一层立即以其原有标志重现，被隐藏父层的子挂载一并不可见但不卸载；栈深与单层子挂载数超限即拒绝，栈保持不变。

失败边界：同一挂载路径被反复压入多层后，解析开始给出错误结论：新压入的一层已经可见，下一次查询却仍返回被压住的旧层；弹出栈顶后原本记录的挂载标志没有恢复，子挂载也跟着消失；解析还穿透了被隐藏的层，直接落到更下面的挂载上，访问范围与隔离边界同时失效。

实现位置：模块 `gsb/batch66-go-safety-sys-02`，文件 `mount_stack_visibility.go`，包名 `task`，核心类型 `MountStackVisibility`。对外接口保持不变：NewMountStackVisibility(cfg MountConfig) *MountStackVisibility；Config() MountConfig；Attach(path string, spec MountSpec) (Layer, error)；Detach(path, mountID string) error；Resolve(path string) (ResolveResult, bool)；Layers(path string) []Layer；Children(mountID string) []Layer；Mount(mountID string) (Layer, bool)；Depth(path string) int；UpdateFlags(mountID string, flags MountFlags) (Layer, error)；Stats() MountStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 挂载路径必须绝对并按段规范化；空路径、相对路径、点段、重复斜杠与末尾斜杠（根路径除外）一律返回 ErrInvalidRequest，挂载标识为空同样拒绝，且不得改变任何栈。
② 首次压栈得到深度 1 的可见层；Resolve 返回最长的可见挂载点，只按完整路径段匹配，"/srv" 不能匹配 "/srvx"。
转换与判定：
③ 同一路径再次压栈时，新层进入栈顶并立即可见，原栈顶转为隐藏；Resolve 只返回栈顶层与其标志，不返回隐藏层。
④ 弹出栈顶后下一层立即恢复可见，其压栈时记录的标志逐项保留；隐藏期间对该层标志的修改在恢复后仍然生效。
⑤ 只允许弹出栈顶；非栈顶层弹出返回 ErrMountBusy，不存在或不属于该路径的标识返回 ErrMountNotFound，栈深、可见性与标志都不得变化。
⑥ 在可见层下创建的挂载归属该层；父层被隐藏时子挂载一并不可见但不被卸载，解析子路径不得穿透隐藏层，只能停在当前可见的祖先层。
⑦ 栈深有上限：压入后超过 MaxLayersPerPath 返回 ErrStackDepth 且栈不变；恰好达到上限仍然接受，只有再压一层才拒绝。
⑧ 单层子挂载数超过 MaxChildMounts 返回 ErrChildBudget，新子挂载不登记，其余子挂载与可见性不受影响。
⑨ 隐藏层重现后，其子挂载回到该层原有的子挂载序列位置，顺序与隐藏前一致。
⑩ 同一挂载标识可出现在不同路径，各自构成独立的栈层与独立标志，弹出其中一处不得影响另一处的深度、可见性与子挂载归属。
终态、快照与统计：
⑪ 快照保存每条路径的完整层序、父层归属、标志与子挂载关系；恢复后的深度、可见性、父子归属与后续弹出结果必须与快照前一致，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，现有内容不变。
⑫ Config 返回生效上限：非正层上限按 1 处理，负的子挂载上限按 0 处理；Stats 返回路径数、层数、可见层数、隐藏层数与子挂载数。

验收口径：验收需给出同一路径两次压栈前后的可见层标识与标志、隐藏父层下子路径的解析结论，以及并发压栈在上限处的成功与拒绝计数。

硬约束：
- 并发/原子：压栈、可见性切换与失败回滚必须同一临界区完成，并发压栈在上限处只能有确定数量的成功者。
- 快照/恢复：层序、标志与父子归属必须随快照往返，恢复后不得重新计算成另一套结构。
- 确定性/顺序：只能压入与弹出栈顶，任何非栈顶操作必须失败关闭。
- 上限/预算：单路径栈深与单层子挂载数同时封顶，超限请求不得留下部分层或子挂载。

## 运行方式

```bash
go test ./...
```
