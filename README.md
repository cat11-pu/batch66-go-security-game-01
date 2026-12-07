# batch66-go-safety-sys-06

模块路径：`gsb/batch66-go-safety-sys-06`
包名：`task`
实现文件：`mlock_budget_arbiter.go`
用例目录：`tests/`

## 题面

每用户维护已锁定字节账本，锁定请求先按进程与用户两级上限校验，任一超限即整笔拒绝且不部分锁定；页锁定与解除按页计量，计量不得为负；派生继承不重复计费，解除与退出按页归还。

失败边界：进程锁定内存后，两级上限开始互相打架：一次请求已经锁下前半页，后半页才因为用户上限不足被拒，计量记录里留下半笔锁定；同一用户的多个进程各自校验上限，合计超过预算却都成功；解除锁定又把同一页归还两次，计量出现负值；派生子进程后，用户已锁字节翻了一倍，父进程与子进程都按整份计费。

实现位置：模块 `gsb/batch66-go-safety-sys-06`，文件 `mlock_budget_arbiter.go`，包名 `task`，核心类型 `MlockBudgetArbiter`。对外接口保持不变：NewMlockBudgetArbiter(cfg MlockConfig) *MlockBudgetArbiter；Config() MlockConfig；RegisterUser(userID string, limitBytes int) (UserInfo, error)；RegisterProcess(processID, userID string, limitBytes int) (ProcessInfo, error)；ForkProcess(parentID, childID string) (ProcessInfo, error)；Lock(processID string, pageIDs []string) (LockResult, error)；Unlock(processID string, pageIDs []string) (UnlockResult, error)；ExecImage(processID string) (ProcessInfo, error)；SwitchUser(processID, userID string) error；UserUsage(userID string) (UserUsage, error)；ProcessUsage(processID string) (ProcessUsage, error)；ExitProcess(processID string) (int, error)；PageState(processID, pageID string) (bool, error)；Stats() MlockStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 用户登记要求标识非空、上限为正；重复返回 ErrUserExists，非法返回 ErrInvalidRequest；页大小由 Config 给出，非正数取 4096。
② 进程登记要求标识唯一、所属用户已登记、进程上限为正；标识重复返回 ErrProcessExists，用户不存在返回 ErrUserNotFound，其余非法请求返回 ErrInvalidRequest。
转换与判定：
③ 锁定按页计量，每页字节数等于页大小；一次请求的全部页必须在同一临界区完成两级校验，任一页已锁定返回 ErrPageLocked，整笔不生效。
④ 进程上限：已锁字节加本次页数乘页大小超过进程上限返回 ErrProcessBudget，整笔拒绝，不留下部分页与部分计量。
⑤ 用户上限：同一用户全部进程的已锁字节加本次新增超过用户上限返回 ErrUserBudget，整笔拒绝，其他进程的计量不变。
⑥ 锁定成功后页进入已锁定集合，进程用量与用户用量同步增加；空页列表、空页标识返回 ErrInvalidRequest。
⑦ 解除按页归还，同一页重复解除只归还一次；未锁定的页在解除时跳过，不产生负值。
⑧ 解除后释放的字节同时从进程用量与用户用量扣除，其他进程可立即使用释放出来的用户额度。
⑨ 派生进程继承父进程已锁定页与进程上限，计入同一用户；继承不增加用户已锁字节，子进程可访问继承页。
终态、快照与统计：
⑩ 进程退出归还其全部已锁页并扣除用量；退出后的查询与再次退出返回 ErrProcessNotFound。
⑪ 共享页被多个进程分别锁定时按各自锁定量计入进程用量、用户侧只按实际锁定量计一次；执行新映像后既有锁定（含栈页）全部保留且计量不变；进程改换用户后既有锁定仍归属原用户计量，新锁定计入新用户。
⑫ 快照保存用户、进程、页锁定与两级用量，恢复后的查询结果与统计一致；Stats 返回用户数、进程数、已锁定页数与已锁定字节数；Restore 拒绝空载荷或非法载荷并返回 ErrBadSnapshot，现有状态不变。

验收口径：验收需给出两级上限同时触顶时的拒绝与零残留、父子进程继承前后的用户已锁字节，以及解除后用户额度的回收结论。

硬约束：
- 原子：两级上限校验与页锁定必须同一临界区完成，失败不得部分生效。
- 上限/预算：每进程与每用户锁定字节同时封顶，任何计量不得为负。
- 幂等：同一页重复解除只归还一次，未锁定页的解除视为空操作。
- 快照/恢复：用户、进程、页锁定与两级用量必须随快照往返，恢复后不得出现未记录的锁定或丢失的计量。

## 运行方式

```bash
go test ./...
```
