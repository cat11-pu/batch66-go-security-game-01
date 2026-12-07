# batch66-go-safety-vuln-06

模块路径：`gsb/batch66-go-safety-vuln-06`
包名：`task`
实现文件：`env_function_export_fence.go`
用例目录：`tests/`

## 题面

任何启动脚本执行之前，环境块中的函数导出必须已按前缀与白名单识别并剥离，脚本可见的名字只能来自保留集合。

失败边界：一次启动过程的审计发现，环境块里带函数定义形态的条目被原样带进启动脚本，脚本因此执行了本不该存在的同名函数；同一函数名出现两次时后一条覆盖前一条；名字带空格或额外等号的条目也进入执行环境。剥离发生在脚本执行之后，已执行的步骤无法撤回，函数体内容也没有任何隔离。

实现位置：模块 `gsb/batch66-go-safety-vuln-06`，文件 `env_function_export_fence.go`，包名 `task`，核心类型 `EnvFunctionExportFence`。数据模型：EnvEntry 只有 Name 与 Value；FenceConfig 含 Prefix、AllowedNames、MaxEntries、MaxEntryBytes 与 MaxBodyBytes；FenceResult 含 Kept、Stripped、Duplicates 与 Discarded；ExecutionResult 含 Visible 与 Steps。对外接口保持不变：NewEnvFunctionExportFence(cfg FenceConfig) *EnvFunctionExportFence；Config() FenceConfig；LoadEnvBlock(entries []EnvEntry) error；Fence() (FenceResult, error)；Exports() []EnvEntry；VisibleFunction(name string) bool；PrepareScript(steps []string) error；ExecuteScript() (ExecutionResult, error)；Stats() FenceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① LoadEnvBlock 接受条目列表并整体校验：条目数超过 MaxEntries、单条目名字与值合计超过 MaxEntryBytes、函数体长度超过 MaxBodyBytes 都返回 ErrEnvTooLarge，已载入条目保持不变。
② 只有名字以 Prefix 开头、以两个百分号结尾、且值以左圆括号右圆括号加空格再加左花括号开头的条目才是函数导出候选；值的其余部分不参与识别。
转换与判定：
③ 候选里的函数名取 Prefix 与结尾百分号之间的部分；名字在 AllowedNames 中则保留，否则剥离并记入 Stripped（记录条目全名），剥离不返回错误。
④ 函数体中出现命令替换、重定向或其他符号不改变剥离结论；裁决只看名字与值的开头，不执行也不求值函数体。
⑤ 同一函数名的候选重复出现时，只保留输入顺序中的第一个，后出现的记入 Duplicates（同样记录条目全名）且不进入保留集合。
⑥ 名字为空、含空白或含额外等号的条目整条丢弃并记入 Discarded，既不算普通变量也不算函数导出。
⑦ 名字带 Prefix 但值不以函数定义开头时按普通变量保留；名字不带 Prefix 的条目同样原样保留。
⑧ Fence 可重复调用：第二次及以后返回与第一次相同的 FenceResult，保留集合不变，统计不重复累加。
终态、快照与统计：
⑨ 剥离必须先于脚本执行：未调用 Fence 就调用 ExecuteScript 返回 ErrNotFenced；未调用 PrepareScript 就执行返回 ErrInvalidScript；脚本只执行一次，第二次返回 ErrAlreadyExecuted。
⑩ 执行结果里的 Visible 为保留集合中函数导出的名字列表，Exports 只返回其中的导出条目；Stripped 与 Discarded 里的名字在任何步骤中都不可见；Steps 按传入顺序原样返回。
⑪ 同一环境块在同一配置下重复处理，Kept、Stripped 与 Duplicates 均按输入顺序排列且顺序一致；Stats 的 Entries 为载入条目数，Kept 为保留条目数，Stripped 与 Duplicates 为名单长度，Executions 为执行次数。
⑫ 大小写不同的等价前缀不视为同一前缀，只按配置字面形式识别；函数体是否闭合不影响剥离边界，只按定义开头判断。快照保留已载入条目、剥离结果、脚本与执行标记，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：需要给出未登记函数剥离后的可见名字集合、同名导出重复时的保留顺序，以及未完成剥离就执行脚本的失败结论。

硬约束：
- 并发/原子：剥离与执行是两次独立的状态迁移，已执行的脚本不因再次剥离而回滚。
- 确定性/顺序：剥离必须先于启动脚本执行，执行前未完成剥离直接失败；同一环境块重复处理得到相同的保留集合与相同顺序。
- 上限/预算：环境块条目数、单条目长度与函数体长度都有上限，超限整块失败。

## 运行方式

```bash
go test ./...
```
