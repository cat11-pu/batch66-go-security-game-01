# batch66-go-safety-sys-09

模块路径：`gsb/batch66-go-safety-sys-09`
包名：`task`
实现文件：`setgroups_gate.go`
用例目录：`tests/`

## 题面

gid 映射的写入必须以禁用 setgroups 标记已落为前提，两类映射各自只允许成功写入一次且失败不残留；标识转换必须逐层进行，未映射与溢出值都不得回映成宿主标识，禁用事实不可撤销。

失败边界：用户命名空间在准备 gid 映射时出现权限越界：调用方还没写禁用 setgroups 的标记就写了 gid 映射，命名空间内仍能调用 setgroups；映射写到一半遇到非法区间，留下半套范围，后续读取一部分标识转换成功、一部分按宿主值返回；嵌套命名空间某一层没有映射，内层标识却被当成宿主标识使用。

实现位置：模块 `gsb/batch66-go-safety-sys-09`，文件 `setgroups_gate.go`，包名 `task`，核心类型 `SetgroupsGate`。对外接口保持不变：NewSetgroupsGate(cfg GateConfig) *SetgroupsGate；Config() GateConfig；CreateNamespace(nsID, parentID string) (Namespace, error)；DisableSetgroups(nsID string) error；EnableSetgroups(nsID string) error；SetgroupsDisabled(nsID string) (bool, error)；WriteUIDMap(nsID string, entries []IDMap) error；WriteGIDMap(nsID string, entries []IDMap) error；UIDMap(nsID string) ([]IDMap, error)；GIDMap(nsID string) ([]IDMap, error)；ToHost(nsID string, id uint32, kind IDKind) (uint32, bool)；AddProcess(nsID, pid string, cred Credential) error；Credential(pid string) (Credential, bool)；Namespace(nsID string) (Namespace, error)；Stats() GateStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 命名空间标识必须非空，登记父必须已存在或为空；重复登记返回 ErrNamespaceExists，未知父与未知命名空间返回 ErrNamespaceNotFound；新命名空间没有禁用标记，也没有 uid 或 gid 映射。

转换与判定：
② 未写禁用标记就写 gid 映射必须拒绝并返回 ErrSetgroupsNotDisabled，gid 映射保持为空，命名空间状态不变。
③ 禁用标记一经写入不可撤销，重复写禁用成功；标记写入后任何重新启用请求都返回 ErrSetgroupsLocked；标记写入前的重新启用请求视为成功且不改变状态。
④ 映射区间必须非空，每段长度大于零，内层与外层的起止都不得越过 uint32 上界，同一映射内层区间之间、外层区间之间都不得重叠；任一非法返回 ErrInvalidMap，且不留下部分区间。
⑤ 映射段数受 MaxMapEntries 封顶，单段长度受 MaxRangeLength 封顶，超过返回 ErrMapBudget 且不写入任何区间；非正上限表示不限制。
⑥ uid 映射与 gid 映射各自只允许成功写入一次，第二次返回 ErrMapAlreadyWritten，第一次写入的区间保持原样、不被替换。
⑦ uid 映射不要求禁用标记，与 gid 映射彼此独立；只写 uid 映射不会改变 gid 映射的存在性。
⑧ 单层转换把内层区间内的标识换算成外层起始值加偏移；落在区间外的标识返回 OverflowID 与 false。
⑨ 溢出值不得回映成宿主标识：未映射标识与溢出值本身都只能得到 OverflowID 与 false，布尔结果必须能区分真实宿主值。
⑩ 嵌套命名空间逐层转换，先转成父命名空间标识，再继续向上一层；任一层缺少对应区间时结果为 OverflowID 与 false，不得返回中间层数值。
⑪ 写入映射不改变命名空间内已登记进程的既有凭据；重复登记进程返回 ErrProcessExists，未知命名空间中的进程登记返回 ErrNamespaceNotFound。

终态、快照与统计：
⑫ 快照保留命名空间树、禁用标记、uid 与 gid 区间、进程凭据；恢复后转换结果与统计一致；Stats 返回命名空间数、已写 uid 映射数、已写 gid 映射数、已写禁用标记数与进程数；Restore 拒绝空载荷与无法识别载荷并返回 ErrBadSnapshot，拒绝时状态不变。

验收口径：验收时需要给出未禁用就写 gid 映射时的拒绝结果、未映射标识转换后的返回值与布尔标记，以及三层命名空间逐层转换得到的宿主标识。

硬约束：
- 并发/原子：两类映射各自只允许一次成功写入，失败不得留下部分区间。
- 快照/恢复：快照必须覆盖标记、区间和凭据，恢复后不得丢失禁用事实与隔离边界。
- 确定性/顺序：gid 映射必须发生在禁用标记之后，标记写入后不可撤销。
- 上限/预算：映射段数与单段长度都必须封顶，封顶后失败关闭而不是截断。

## 运行方式

```bash
go test ./...
```
