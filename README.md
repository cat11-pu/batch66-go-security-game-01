# batch66-go-safety-sys-05

模块路径：`gsb/batch66-go-safety-sys-05`
包名：`task`
实现文件：`seccomp_filter_inheritance.go`
用例目录：`tests/`

## 题面

seccomp 过滤器继承须让进程树内每个线程的过滤器栈、模式与 no_new_privs 在 fork、exec、TSYNC、并发安装和快照往返后保持自洽，任何被拒绝的安装不得留下半生效状态。

失败边界：旧实现把过滤器记在进程级，fork 后父子共享同一份栈，子进程安装会污染父进程；TSYNC 遇到不可中断线程时先给前面的线程压入过滤器再报错，留下部分线程生效。未置 no_new_privs 的安装被放行，exec 后又把过滤器与特权位一起清空，strict 下仍能叠加。

实现位置：模块 `gsb/batch66-go-safety-sys-05`，文件 `seccomp_filter_inheritance.go`，包名 `task`，核心类型 `SeccompFilterInheritance`。对外接口保持不变：`NewSeccompFilterInheritance(cfg Config) (*SeccompFilterInheritance, error)`；`Spawn(pid string) error`；`Fork(parentPID string, childPID string) error`；`AddThread(pid string) error`；`SetNoNewPrivs(pid string, enabled bool) error`；`NoNewPrivs(pid string) (bool, error)`；`Version(pid string) (uint64, error)`；`Install(pid string, thread int, expectedVersion uint64, spec FilterSpec) error`；`Tsync(pid string, expectedVersion uint64, spec FilterSpec) error`；`SetMode(pid string, expectedVersion uint64, mode Mode) error`；`Mode(pid string) (Mode, error)`；`Exec(pid string) error`；`MarkThreadStuck(pid string, thread int, stuck bool) error`；`ThreadStates(pid string) ([]ThreadState, error)`；`Decide(pid string, thread int, syscall string) (Decision, error)`；`Snapshot() (Snapshot, error)`；`Restore(snap Snapshot) error`；`Stats() (Stats, error)`；`Processes() ([]string, error)`。

落地规则：
初始与登记：
① 配置与根进程：四个上限依次取一至一百二十八、一至二百五十六、一至六十四、一至四千零九十六，越界返回 ErrInvalidConfig；Spawn 空名、重名、超上限分别返回 ErrInvalidProcessName、ErrProcessExists、ErrProcessLimit；新进程单线程零、模式 disabled、no_new_privs 假、版本零。
② 派生继承：Fork 的父进程未知返回 ErrUnknownProcess，子名占用返回 ErrProcessExists；子进程深拷贝线程零的栈、模式与 no_new_privs，重置为单线程零，版本归零，父进程不变，Forks 与 FiltersInherited 累加。
③ 线程登记：AddThread 复制线程零的栈并追加，编号递增不复用，达 MaxThreads 返回 ErrThreadLimit 且不改集合，新线程 stuck 假，AddedThreads 加一。
转换与判定：
④ 特权准入：SetNoNewPrivs 由假置真幂等，置真后清除返回 ErrNoNewPrivsImmutable；Install 与 Tsync 在 no_new_privs 假时返回 ErrNoNewPrivsRequired 且不改版本、栈与统计。
⑤ 安装校验：Install 的 expectedVersion 不符返回 ErrStaleVersion，strict 返回 ErrStrictMode；名空、指令非正、动作越界、errno 缺值、syscall 空或重复返回 ErrInvalidFilter；指令超 MaxInstructions 返回 ErrInstructionBudget，栈深达 MaxDepth 返回 ErrDepthLimit，未知进程或线程报错。
⑥ 安装生效：通过后只压入指定线程栈顶，深度为压入前栈长；模式由 disabled 推进到 filter，版本与 Installs 加一；失败零改动，可继续叠加至深度上限。
⑦ TSYNC 原子：Tsync 先预检全部线程，任一 stuck 返回 ErrThreadStuck，栈深达上限返回 ErrDepthLimit，指令超预算返回 ErrInstructionBudget；预检失败时线程、模式、版本与栈不变，TsyncFailures 加一；通过后同一过滤器压入每个线程栈顶，模式推进到 filter，版本与 Tsyncs 加一，不许部分生效。
⑧ 并发互斥：Install、Tsync 与 SetMode 都以 expectedVersion 比较交换，同一版本上并发调用恰好一个成功，其余返回 ErrStaleVersion 且零改动。
⑨ 模式与 exec：SetMode 只接受 filter 到 strict，其余返回 ErrInvalidTransition，strict 后 Install 与 Tsync 返回 ErrStrictMode；Exec 保留线程零的栈、模式与 no_new_privs，丢弃其余线程，版本与 Execs 加一，strict 下同样成功，之后 nnp 真且非 strict 仍可安装。
终态、快照与统计：
⑩ 裁决顺序：Decide 从最新过滤器向最旧遍历，第一个命中 syscall 规则或默认动作非 allow 的过滤器给出结果并带过滤器名；errno 动作返回 errno，trap 返回陷阱，全部放行返回 allow；未知进程、线程或空 syscall 返回错误且不计统计；成功累加 Decisions，拒绝累加 Denied，陷阱累加 Trapped。
⑪ 快照与统计：Snapshot 深拷贝配置、模式、no_new_privs、版本、线程、栈与统计，进程按名、线程按编号、规则按 syscall 升序；Restore 零值配置返回 ErrInvalidSnapshot，配置不符返回 ErrSnapshotMismatch，成功后整体替换并逐项相等；Stats、ThreadStates 与 Processes 返回副本，只累计成功操作。

验收口径：验收以栈深、模式终态、TSYNC 零残留、裁决与快照往返为准：同一安装序列得到同一裁决与模式，并发安装只有一个成功，失败路径等于调用前状态。

硬约束：
- 并发/原子：安装、栈追加、模式推进与统计累加同一互斥区，TSYNC 预检失败零改动。
- 快照/恢复：栈、规则、模式、no_new_privs、版本、线程与统计深拷贝往返一致。
- 确定性/顺序：裁决最新优先，快照与线程按名和编号升序，不依赖 map 遍历。
- 上限/预算：进程、线程、深度与指令数封顶，超限失败关闭且不消耗版本。

## 运行方式

```bash
go test ./...
```
