# batch66-go-safety-auth-09

模块路径：`gsb/batch66-go-safety-auth-09`
包名：`task`
实现文件：`pin_attempt_persistence.go`
用例目录：`tests/`

## 题面

剩余尝试次数、最近失败时刻与阻塞标记必须先写入非易失记录再返回结果，掉电重启按记录恢复；次数归零进入阻塞终态，只有完整重置才能清零并轮换凭据，持久化失败按失败关闭处理。

失败边界：设备掉电重启后，剩余尝试次数回到了满值；次数已经归零并进入阻塞，换一根传输线又能继续校验；重置口令用过一次仍然有效。攻击者因此可以靠反复断电绕开限制，审计方也无法判断某次失败是否真的落到了非易失记录。

实现位置：模块 gsb/batch66-go-safety-auth-09，文件 pin_attempt_persistence.go，包名 task，核心类型 PinAttemptPersistence。对外接口保持不变：NewPinAttemptPersistence(cfg PinConfig, store RecordStore) *PinAttemptPersistence；Config() PinConfig；SetTick(tick int64) error；Tick() int64；Open() error；SetPIN(pin string) (string, error)；Verify(pin string) (AttemptResult, error)；Remaining() (int, error)；Blocked() (bool, error)；Reset(resetCredential, newPIN string) (string, error)；SetTransport(name string) error；Record() (PinRecord, error)；Stats() PinStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Open 从非易失槽位载入记录，空载荷表示尚未写入并按最大次数初始化；未 Open 时除 Config 与 Tick 外的操作返回 ErrNotOpened。
② SetPIN 只在尚未设置时成功，PIN 为空或最大次数非正返回 ErrInvalidRequest；成功后返回初始重置凭据，记录把剩余次数置为最大次数。
转换与判定：
③ Verify 在未设置 PIN 时返回 ErrNotProvisioned，阻塞时返回 ErrBlocked；PIN 正确时把剩余次数和连续失败数恢复到基线并持久化，返回 Allowed 为真。
④ PIN 错误时先写记录再返回：剩余次数减一、连续失败数加一、记录最近失败时刻；返回 Allowed 为假并给出新的剩余次数，减到零时 Blocked 为真。
⑤ 持久化写入失败按失败关闭处理，返回 ErrPersistence，设备进入故障态；故障态下后续校验与重置都返回 ErrPersistence，只有重新 Open 成功才恢复。
⑥ 同一电源周期内的连续失败逐次递减；每次失败都必须先落盘再返回，掉电不得回滚已经写下的失败。
⑦ 阻塞是终态：重启、重新 Open 或切换传输层都不清除，只有携带当前重置凭据的完整重置才能清零；阻塞状态下正确的 PIN 也不得放行。
⑧ Reset 校验重置凭据，不匹配返回 ErrBadResetCredential；新 PIN 为空返回 ErrInvalidRequest 且不消耗凭据；成功后记录清零、重置次数加一，旧凭据立即废止并返回新凭据。
⑨ SetTransport 记录最近一次校验使用的传输层，空名称返回 ErrInvalidRequest；切换传输层只改记录字段，不改变剩余次数和阻塞标记。
终态、快照与统计：
⑩ Record 返回剩余次数、连续失败数、阻塞标记、最近失败时刻、传输层与重置次数；Stats 返回本次载入后的校验次数、失败次数、重置次数与当前阻塞标记，两者都不包含 PIN 或重置凭据原文。
⑪ 时钟只能前进，SetTick 回拨返回 ErrInvalidRequest；Snapshot 导出记录、PIN 摘要、重置凭据摘要与计数，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot 且保持原状，恢复后的记录要同步写回槽位。

验收口径：应给出失败一次后掉电重启的剩余次数、阻塞后重启与切换传输层的结论，以及重置前后凭据与剩余次数的变化。

硬约束：
- 顺序/终态：失败先持久化再返回，阻塞只能完整重置。
- 快照/恢复：记录、摘要与计数随快照往返，恢复后能继续掉电重启。
- 幂等/轮换：重置凭据一次一换，旧凭据立即失效。
- 失败关闭：持久化失败必须拒绝继续校验。

## 运行方式

```bash
go test ./...
```
