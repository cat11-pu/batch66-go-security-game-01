# batch66-go-safety-sys-11

模块路径：`gsb/batch66-go-safety-sys-11`
包名：`task`
实现文件：`nice_inheritance_guard.go`
用例目录：`tests/`

## 题面

优先级的数值必须在派生与执行新映像后继续有效，非特权主体只能把它调大且不得自行回调，权限裁决与数值写入必须按提交次序线性化，任何拒绝都不得改变数值与提交序号。

失败边界：进程调整优先级数值后出现反向变化：非特权调用方越过权限边界把数值调小，系统接受了；一个线程调整后，别的线程看到的还是旧值；进程执行新映像后数值回到默认；并发调整的结果与提交顺序对不上，后提交的值被先提交的值覆盖。

实现位置：模块 `gsb/batch66-go-safety-sys-11`，文件 `nice_inheritance_guard.go`，包名 `task`，核心类型 `NiceInheritanceGuard`。对外接口保持不变：NewNiceInheritanceGuard(cfg NiceConfig) *NiceInheritanceGuard；Config() NiceConfig；Spawn(parentPID, pid string, privileged bool) error；Process(pid string) (ProcessNice, error)；AddThread(pid, threadID string) error；Threads(pid string) ([]string, error)；SetNice(pid, threadID string, value int, actor Actor) (AdjustResult, error)；GetNice(pid string) (int, error)；ThreadNice(pid, threadID string) (int, error)；SetPolicy(pid, policy string) (string, error)；Policy(pid string) (string, error)；Exec(pid string) error；Stats() NiceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 构造时登记根进程 init，数值为零、策略为 other、线程为 main 且带特权；派生要求父进程已存在、标识非空、不得自派生，同名返回 ErrProcessExists，未知父返回 ErrProcessNotFound。
② 子进程在派生时继承父进程当时的数值，之后父进程再调整不影响已存在的子进程；派生时记录目标进程是否带特权。

转换与判定：
③ 非特权主体只能把数值调大或保持不变；任何调小请求返回 ErrNiceDecreaseRejected，数值与提交序号都不变化。
④ 非特权主体调大后不能自行回调，必须由特权主体恢复；特权主体可以把数值调到区间内任意值，调小时结果标记为恢复。
⑤ 数值必须落在配置区间内，越界返回 ErrNiceOutOfRange；调用方标识为空返回 ErrInvalidRequest；未知进程返回 ErrProcessNotFound，未知线程返回 ErrThreadNotFound。
⑥ 每次成功调整按提交分配严格递增的序号，并返回调整后的数值与序号；并发调整按提交次序生效，后提交的结果覆盖先提交的结果。
⑦ 调整以调用线程所在的进程为单位记录，并作用于该进程的全部线程；线程只是发起入口，不单独保存数值。
⑧ AddThread 要求线程标识非空且在进程内唯一，重复返回 ErrThreadExists，空标识返回 ErrInvalidRequest；Threads 按登记次序返回全部线程。
⑨ 调度策略与数值分开记录；SetPolicy 只改变策略，不改变数值；策略只接受 other、batch、idle、fifo、rr，其余返回 ErrInvalidPolicy，空策略返回 ErrInvalidRequest。
⑩ Exec 记录进程执行新映像，保留数值、线程与策略，只增加执行次数；未知进程执行返回 ErrProcessNotFound。
⑪ 进程执行新映像不会给非特权主体带来恢复权限，调小仍然被拒绝；特权主体此后的恢复请求照常生效。

终态、快照与统计：
⑫ 快照保留进程数值、线程集合、策略、特权标记、执行次数、调整序号与统计；恢复后行为一致；Stats 返回进程数、线程数、调整次数、拒绝次数、恢复次数、执行次数与最后提交序号；Restore 拒绝空载荷与无法识别载荷并返回 ErrBadSnapshot，拒绝时状态不变。

验收口径：验收时需要给出非特权调大后再调小时的拒绝结果、特权恢复前后的数值与提交序号，以及并发调整结束后最终值与最大提交序号的对应关系。

硬约束：
- 并发/原子：权限裁决与数值写入落在同一临界区，并发调整按提交序号线性化，后提交覆盖先提交。
- 快照/恢复：快照覆盖数值、策略与序号，恢复后不得出现序号回退或数值重置。
- 确定性/顺序：非特权调整只允许数值单调不减，回调失败关闭。
- 继承：派生与执行新映像都保留已有数值，不得回到默认值。

## 运行方式

```bash
go test ./...
```
