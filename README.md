# batch66-go-safety-auth-11

模块路径：`gsb/batch66-go-safety-auth-11`
包名：`task`
实现文件：`continuous_access_evaluation.go`
用例目录：`tests/`

## 题面

资源端始终以关键事件为界判定令牌陈旧，陈旧令牌一律拒绝并改走一次性挑战，事件序号只能前进，快照往返不得让旧序号或已用挑战复活。

失败边界：资源端在关键事件登记之后仍然接受旧令牌：主体换了组、会话被撤销，签发时刻早于事件的令牌照样按缓存命中放行。有的会话被要求重新认证，拿到的挑战值却可以反复使用，甚至能拿另一个会话的挑战值直接通过。关键事件序号还能被写回更小的值，让更早的令牌重新变成有效。

实现位置：模块 `gsb/batch66-go-safety-auth-11`，文件 `continuous_access_evaluation.go`，包名 `task`，核心类型 `ContinuousAccessEvaluation`。对外接口保持不变：NewContinuousAccessEvaluation(cfg EvaluationConfig) *ContinuousAccessEvaluation；Config() EvaluationConfig；SetNow(now time.Time)；RegisterCriticalEvent(subject, session string, sequence int, claim string) (CriticalEvent, error)；Evaluate(claims TokenClaims) (Decision, error)；Answer(subject, session, challenge string, claims TokenClaims) (Decision, error)；PendingChallenge(subject, session string) (Challenge, bool)；SessionState(subject, session string) (SessionState, bool)；AdvancedSequence(subject string) int；Stats() EvaluationStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 登记关键事件要求主体非空、序号为正、事件名为非空；不满足返回 ErrInvalidEvent，登记时刻取当前时钟。
② 同一主体的事件序号只能前进，序号相同也按不前进处理；小于已登记最大序号返回 ErrStaleEventSequence，序号相同但内容不同不得覆盖已登记事件，最大序号保持不变。
③ 每个主体保留的关键事件受 MaxEventsPerSubject 限制；达到上限返回 ErrEventBudget 且不改变状态；非正上限表示不限制。
④ 令牌声明要求主体、会话、令牌标识非空且签发时刻非零；不满足返回 ErrInvalidClaims。
转换与判定：
⑤ 令牌签发时刻晚于该会话可见的最近事件时刻时，Evaluate 放行；没有任何事件时同样放行。
⑥ 令牌签发时刻不晚于最近事件时刻时，Evaluate 不放行并返回带挑战值的决定；同一会话已有未过期且未使用的挑战时返回同一个挑战值，不重复发放。
⑦ 挑战的签发时刻取当前时钟，过期时刻为签发时刻加 ChallengeWindow，到达该时刻即失效；挑战值绑定主体与会话。
⑧ Answer 要求主体、会话、令牌三项与挑战登记一致，否则返回 ErrChallengeInvalid；挑战值不存在返回 ErrNoChallenge。
⑨ 挑战成功回答后即作废，再次回答同一挑战值返回 ErrChallengeUsed，新令牌沿用旧挑战值时同样按已用处理。
⑩ 回答携带的令牌仍早于或等于最近事件时刻时返回 ErrTokenStillStale，挑战保持未使用；新令牌通过核验后放行并清除待答挑战。
⑪ 事件可以只作用于一个会话，也可以作用于主体的全部会话；只作用于单个会话的事件不得让其他会话的令牌变成陈旧，同一主体多会话中只有一个受影响时按登记时的会话归属判定。
终态、快照与统计：
⑫ 快照保留事件、最大序号、挑战的已用标记与过期时刻以及计数器；恢复后序号从原值继续前进，已用挑战不得复活，未用挑战仍可回答；Stats 返回主体数、会话数、事件数、待答挑战数、已发挑战数、放行数与拒绝数。

验收口径：关键事件登记后的放行与挑战结论、挑战往返的次数统计，以及快照恢复后序号与挑战状态的校验结果都需要交回。

硬约束：
- 并发/原子：同一会话的并发 Evaluate 只能产生一个挑战值，并发 Answer 同一挑战只能有一次成功。
- 快照/恢复：事件序号、挑战已用标记与计数器必须随快照往返，恢复后旧序号不得重新可用。
- 失效/一次性：挑战值只能使用一次，挑战窗口内旧令牌一律拒绝，不得命中缓存放行。

## 运行方式

```bash
go test ./...
```
