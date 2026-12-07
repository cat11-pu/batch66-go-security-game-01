# batch66-go-safety-sys-08

模块路径：`gsb/batch66-go-safety-sys-08`
包名：`task`
实现文件：`child_rusage_meter.go`
用例目录：`tests/`

## 题面

子进程的资源用量必须只在回收时、且只向它的登记父进程累计一次；重复回收、仍在运行的子进程与跨层上卷都不得产生第二次或越层的计入，累计账、字段封顶与回收记录在任何失败路径上都必须保持不变。

失败边界：子进程回收后，隔离边界上的累计用量出现偏差：同一个子进程被回收两次时用量被加了两次；孙进程退出后，其用量直接出现在祖父账上，而父进程被回收时又加了一遍；还有子进程仍在运行，用量却已经进了父进程累计。

实现位置：模块 `gsb/batch66-go-safety-sys-08`，文件 `child_rusage_meter.go`，包名 `task`，核心类型 `ChildRusageMeter`。对外接口保持不变：NewChildRusageMeter(cfg RusageConfig) *ChildRusageMeter；Config() RusageConfig；Spawn(parentID, childID string, own Usage) error；Stop(pid string) error；Reap(parentID, childID string) (ReapResult, error)；Account(pid string) (Usage, error)；ChildUsage(pid string) (Usage, bool)；State(pid string) (ChildState, error)；Exec(pid string) error；Exit(pid string) error；Children(pid string) ([]string, error)；Stats() RusageStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 构造时登记根进程 init，累计账为零；派生要求父进程已存在、父子标识非空、不得自派生；同名进程返回 ErrProcessExists，未知父返回 ErrParentNotFound，任一用量字段为负返回 ErrInvalidRequest。
② 新派生进程处于运行态，自身用量单独记录，累计账从零开始；仍在运行的子进程用量不得进入父进程累计账。

转换与判定：
③ Stop 把运行态改为停止态；重复 Stop 视为成功；已回收进程再 Stop 返回 ErrAlreadyReaped；未知进程返回 ErrProcessNotFound。
④ Reap 只接受停止态子进程；运行态返回 ErrChildRunning 且账目不变；登记父不是请求中的父返回 ErrNotParent；父不存在返回 ErrParentNotFound，子不存在返回 ErrChildNotFound。
⑤ 回收时把子进程自身用量与它已回收子进程的累计用量一并加到父账，返回本次实际增量与父账总额；孙进程用量先上卷到其父，父被回收时才随父进入祖父，不得在祖父处直接计入。
⑥ 同一子进程只累计一次；再次回收返回 AlreadyReaped 为真、本次增量为零、父账保持不变。
⑦ 每个用量字段受 MaxUsageField 封顶，超过时按封顶值计入，本次增量是封顶后的实际差额；非正上限表示不限制。
⑧ 每个父进程的成功回收记录数受 MaxReapRecords 封顶，超过返回 ErrReapRecordBudget，子进程保持停止态且父账不变；重复回收不占用记录。
⑨ 父进程执行新映像后保留其累计账、子进程记录与父子关系；对未知进程执行返回 ErrProcessNotFound。
⑩ 进程退出后其累计账与名下记录消失，后续查询返回 ErrProcessNotFound，父进程再回收它返回 ErrChildNotFound；根进程不允许退出。

终态、快照与统计：
⑪ 快照保留进程标识、登记父、自身用量、累计账、状态、执行标记与回收记录；恢复后查询结果与统计与原状态一致；Stats 返回进程数、子进程数、运行/停止/已回收数量、回收记录数与根累计账。
⑫ Restore 拒绝空载荷与无法识别载荷并返回 ErrBadSnapshot，拒绝时现有进程、账目与记录全部保持不变。

验收口径：验收时需要给出三层进程关系中每次回收的增量与父账总额、字段封顶时的实际增量，以及同一子进程被并发回收后的审计累计次数。

硬约束：
- 并发/原子：同一子进程被并发回收也只能累计一次，增量只能落到父账一次。
- 快照/恢复：快照必须覆盖累计账与回收记录，恢复后不得重新累计已回收进程。
- 确定性/顺序：孙进程用量必须先上卷到父、再随父上卷，任何一次回收都不得跨层直接计入。
- 上限/预算：字段值与每个父进程的回收记录数都必须封顶，封顶后失败关闭而不是溢出或覆盖旧记录。

## 运行方式

```bash
go test ./...
```
