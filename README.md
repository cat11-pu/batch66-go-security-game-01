# batch66-go-safety-sys-04

模块路径：`gsb/batch66-go-safety-sys-04`
包名：`task`
实现文件：`chown_transition_guard.go`
用例目录：`tests/`

## 题面

属主与属组变更一律整笔裁决，任一步失败则属主、属组与模式全部保持原值；非特权主体不得改变属主，也只能把属组改到自己所属的组集合内；只有实际变化才清除设置标识位，未变化则原样保留。

失败边界：一次属组变更把文件的设置用户标识位与设置组标识位一起带走了，但调用方只改了属组；另一次请求同时给出属主与属组，属主一步已经写入，属组一步因为目标组不存在而失败，文件却停留在只改了属主的中间状态。非特权调用方还能把文件属组改成自己并不属于的组，旧属主在属主变更后仍被当作属主放行。

实现位置：模块 `gsb/batch66-go-safety-sys-04`，文件 `chown_transition_guard.go`，包名 `task`，核心类型 `ChownTransitionGuard`。对外接口保持不变：NewChownTransitionGuard(cfg ChownConfig) *ChownTransitionGuard；Config() ChownConfig；AddGroup(gid int) error；KnownGroups() []int；RegisterFile(fileID string, owner, group int, mode uint32) (FileRecord, error)；Chown(req ChownRequest) (ChownResult, error)；Stat(fileID string) (FileRecord, bool)；Files() []FileRecord；Stats() ChownStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 组标识必须非负且只能登记一次，重复返回 ErrGroupExists；文件标识非空且唯一，属主与属组非负，模式只能包含 07777 范围内的权限位，越界返回 ErrInvalidRequest。
② 登记文件时目标属组必须已存在，否则返回 ErrGroupUnknown；文件数超过 MaxFiles 返回 ErrFileBudget，不留下记录。
转换与判定：
③ 非特权主体改变属主一律返回 ErrPrivilegeRequired，文件各字段保持不变。
④ 非特权主体改变属组必须是文件属主，否则返回 ErrNotOwner；目标组必须在该主体的组集合内，否则返回 ErrGroupNotPermitted。
⑤ 目标属组必须已登记，未登记返回 ErrGroupUnknown；该检查对特权主体同样生效。
⑥ 属主或属组发生实际变化时清除设置用户标识与设置组标识位，保留粘滞位与权限位；没有实际变化时两位保留。
⑦ 同一请求同时给出属主与属组时先裁决属主再裁决属组；任一步失败整笔不生效，属主、属组与模式全部保持原值。
⑧ 属主变更后旧属主立即失去属主资格，之后以旧属主身份改属组返回 ErrNotOwner。
⑨ 属主改为同一值但属组发生变化时，标识位清理由属组变化触发，而不是由属主字段是否出现决定。
⑩ 目标属组等于当前属组且调用方是属主时视为允许的空操作，不清理标识位，也不把请求记为实际变化。
⑪ Stats 返回文件数、不同属主数、不同属组数与累计标识位清理次数，清理次数只统计确实清除了标识位的请求；Files 按文件标识排序返回记录副本，调用方改写副本不得影响内部记录。
终态、快照与统计：
⑫ 快照保存组集合、文件记录与累计清理次数，恢复后记录、组集合与后续裁决一致；Restore 拒绝空载荷或非法载荷并返回 ErrBadSnapshot，现有状态不变；Config 返回文件数上限。

验收口径：验收需给出非特权改属组被拒时的字段快照、属组实际变化前后的模式位，以及并行改属主后的最终属主与清理次数。

硬约束：
- 原子性：属主与属组变更、标识位清理必须同一临界区完成，任一步失败整笔回滚。
- 权限：非特权主体不得改变属主，只能在本组集合内改属组，越权一律失败关闭。
- 确定性：标识位清理只由实际变化触发，同一输入在相同前置状态下必须得到相同结论。
- 快照/恢复：组集合、记录与清理计数必须随快照往返，恢复后不得放宽或收紧裁决。

## 运行方式

```bash
go test ./...
```
