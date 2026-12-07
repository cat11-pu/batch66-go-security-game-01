# batch66-go-safety-vuln-07

模块路径：`gsb/batch66-go-safety-vuln-07`
包名：`task`
实现文件：`symlink_chain_fence.go`
用例目录：`tests/`

## 题面

解析的每一步都必须把路径约束在登记根之内：逐段展开、循环即失败、任何阶段越界都拒绝，失败只返回零值结果。

失败边界：一个运行在受限沙箱里的文件读取流程出现了越界：链接目标里带上级引用，路径在展开过程中离开了登记根，最终仍被当成合法目标返回；另一条链接链绕回自身，解析没有报循环而是不断展开直到耗尽次数；还有一次解析中途失败，调用方却拿到展开到一半的路径继续使用。隔离边界因此形同虚设，读取流程可以碰到登记根之外的内容。

实现位置：模块 `gsb/batch66-go-safety-vuln-07`，文件 `symlink_chain_fence.go`，包名 `task`，核心类型 `SymlinkChainFence`。数据模型：SymlinkEntry 只有 Path 与 Target；FenceConfig 含 MaxExpansions、MaxSegments 与 MaxTargetBytes；ResolveResult 含 Path、Expansions 与 Depth。对外接口保持不变：NewSymlinkChainFence(cfg FenceConfig) *SymlinkChainFence；Config() FenceConfig；RegisterRoot(root string) error；Roots() []string；AddLink(linkPath, target string) error；RemoveLink(linkPath string) error；Resolve(path string) (ResolveResult, error)；ResolveWithin(root, path string) (ResolveResult, error)；Stats() FenceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Resolve 接受的路径必须是绝对路径并以分隔符开头；重复分隔符与单点段折叠，空路径返回 ErrInvalidPath；ResolveWithin 的相对写法按给定根拼接后再折叠。
② 登记根按字面路径使用并去掉末尾分隔符后去重；未登记任何根时任何解析都返回 ErrOutsideRoot；登记根自身即使与某个链接同名，也按字面路径作为基准，不再展开。
转换与判定：
③ 相对链接目标以链接所在目录为基准解析，绝对目标从根重新开始；目标按原样保存，展开时才折叠。
④ 路径逐段处理，每遇到一个已登记链接就展开并重新从目标开头继续；展开次数超过 MaxExpansions 返回 ErrExpansionBudget。
⑤ 处理段数超过 MaxSegments 返回 ErrPathTooDeep；目标为空返回 ErrInvalidPath，链接目标长度超过 MaxTargetBytes 在 AddLink 时返回 ErrTargetTooLong，两个上限非正时都表示不限制。
⑥ 上级引用先折叠再判断归属：折叠结果离开全部登记根时返回 ErrOutsideRoot，不把上级引用夹在根边界内。
⑦ 每一阶段折叠或展开之后都要核对归属，任一中间路径离开登记根即失败，不等到最终路径才判断。
⑧ 同一次解析中再次展开同一个链接路径判为循环，返回 ErrCycle；循环判断按链接路径，不按目标文本。
⑨ RemoveLink 只删除登记项，未知链接返回 ErrInvalidPath；重复添加同一路径返回 ErrLinkExists。
终态、快照与统计：
⑩ 解析失败只返回零值 ResolveResult，不返回中间路径或部分目标；成功时 Path 为折叠后的最终绝对路径，Expansions 为实际展开次数，Depth 为最终路径段数；Stats 的 Roots 与 Links 为当前登记数，Resolved 与 Rejected 为成功与失败解析次数。
⑪ ResolveWithin 以给定根为唯一允许范围，路径可以是相对该根的写法，也可以是绝对路径；结果离开该根返回 ErrOutsideRoot，未登记该根同样拒绝。
⑫ 链接目标以分隔符结尾不改变解析结果，只按折叠后的路径判断；悬空链接作为最后一段时按普通路径处理。快照保留根集合与链接表，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：需要给出越界路径的拒绝阶段、链接链回到自身的循环判定，以及展开次数达到上限时的失败结论。

硬约束：
- 并发/原子：解析失败不返回中间路径或部分目标。
- 确定性/顺序：逐段展开，上级引用先折叠；同一根集合与链接表对同一路径重复解析得到相同结果。
- 上限/预算：展开次数与段数都有上限。

## 运行方式

```bash
go test ./...
```
