# batch66-go-game-dev-04

模块路径：`gsb/batch66-go-game-dev-04`
包名：`task`
实现文件：`dialogue_topic_budget.go`
测试目录：`tests/`

## 题面

每轮对话的提问配额必须在首次提问时原子扣减并把话题转为只读摘要，配额耗尽后新解锁话题只见标题不可提问；退出会话按新代际重置配额与话题状态。

失败边界：同一话题连续追问会反复扣除提问配额；配额用完后新解锁的话题仍能被提问；退出对话再进入，之前问过的话题仍然显示已问，首次答复也被当成了新答复再次扣配额。对话进行到一半时获得的关键词立刻参与判定，导致同一帧内话题先锁后开，玩家看到的话题列表与可问结果对不上。

实现位置：模块 `gsb/batch66-go-game-dev-04`，文件 `dialogue_topic_budget.go`，包名 `task`，核心类型 `DialogueTopicBudget`。对外接口保持不变：NewDialogueTopicBudget(cfg DialogueConfig) *DialogueTopicBudget；Config() DialogueConfig；Frame() int；Quota() int；Active() bool；BeginSession(req SessionRequest) (SessionInfo, error)；EndSession() (DialogueExit, error)；LearnKeyword(keyword string) error；AdvanceFrame(frames int) (int, error)；VisibleTopics() []TopicView；TopicViewOf(topicID string) (TopicView, bool)；AskedTopics() []string；KnownKeywords() []string；AskTopic(req AskRequest) (Answer, error)；Stats() DialogueStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① BeginSession 要求会话标识非空且帧号不回退；新会话代际加一并重置配额与话题状态，已有会话未结束返回 ErrSessionActive。
② 未开始会话时提问、学关键词、推进帧或结束会话返回 ErrNoSession；结束会话后旧代际的提问一律拒绝。
转换与判定：
③ 话题按配置顺序可见，最多 MaxVisibleTopics 个，可见列表按配置顺序稳定输出，不随提问顺序改变；超出可见上限的话题提问返回 ErrTopicNotVisible，未知话题返回 ErrUnknownTopic。
④ 话题的全部关键词都在已知集合中才解锁；未解锁话题可见标题但提问返回 ErrTopicLocked。
⑤ 首次提问已解锁话题扣一格配额并把话题转为已问，返回首次答复与剩余配额；配额为 0 时返回 ErrNoQuota，话题保持未问。
⑥ 已问话题再次提问返回首次答复，Cached 为 true，不再扣配额，追问次数加一。
⑦ 单话题追问达到 MaxFollowUps 后再提问返回 ErrFollowUpLimit，不改变配额与已问状态。
⑧ 同一请求编号只生效一次，重复返回 ErrDuplicateRequest，不重复扣配额也不增加追问次数。
⑨ LearnKeyword 只登记待生效关键词；推进至少一帧后才参与解锁判定，同一帧内获得的关键词不影响本帧可见与可问状态。
⑩ 配额耗尽后新解锁话题仍出现在可见列表但状态为 QuotaBlocked，提问返回 ErrNoQuota。
终态、快照与统计：
⑪ EndSession 结束当前会话并按新代际重置配额与已问记录；已问记录不跨代保留。
⑫ 快照保留代际、帧号、剩余配额、已知与待生效关键词、已问话题、追问次数与已见请求编号；恢复后同一请求编号仍视为重复，配额与代际从原值继续，空载荷返回 ErrBadSnapshot 且原状态不变。

验收口径：验收需给出同一话题连续提问的配额变化、已问话题的只读摘要，以及配额耗尽后新话题的可见性结论，并说明追问次数与配额为何要分开计数。

硬约束：
- 并发/原子：配额扣减与话题转已问必须原子完成，任一步失败两者都不改变。
- 确定性/顺序：同一话题重复提问返回首次答复且只扣一次配额，同一请求编号只生效一次；所有判定只认显式推进的逻辑帧，不读取系统时钟。
- 上限/预算：单轮提问配额、单话题追问次数与可见话题数都是硬限制，越界必须失败关闭，可见上限只影响可见列表，不改变话题配置。
- 快照/恢复：快照往返后代际、配额与已问记录必须逐项一致。

## 运行方式

```bash
go test ./...
```
