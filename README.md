# batch66-go-safety-auth-08

模块路径：`gsb/batch66-go-safety-auth-08`
包名：`task`
实现文件：`kbdint_prompt_binding.go`
用例目录：`tests/`

## 题面

一轮提示的序号、回显标记与回答预算在轮次开始时确定，回答必须按序号逐项对应且数量一致；空回答合法但不得缺项，错位、重复或越预算都终止本轮，部分成功只保留已确认提示且不能开下一轮。

失败边界：一轮键盘交互认证里，回答比提示少一项时连接继续推进；累计回答字节已经到顶，追加的回答仍被接收；部分成功的轮次直接跳到了下一轮。审计时无法确认每个提示到底对应了哪条回答，也无法确认回答是否越过了轮次开始时定下的预算。

实现位置：模块 gsb/batch66-go-safety-auth-08，文件 kbdint_prompt_binding.go，包名 task，核心类型 KbdintPromptBinding。对外接口保持不变：NewKbdintPromptBinding(cfg RoundConfig) *KbdintPromptBinding；Config() RoundConfig；BeginRound(roundID string, spec RoundSpec) error；AddPrompt(roundID string, prompt Prompt) error；Answer(roundID string, sequence int, answer string) error；Confirm(roundID string) (RoundInfo, error)；TerminateRound(roundID string) error；Round(roundID string) (RoundInfo, error)；Pending(roundID string) ([]Prompt, error)；Stats() KbdintStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① BeginRound 校验轮次标识与用户名非空，提示数在 1 到 MaxPrompts 之间，回答字节预算在 0 到 MaxAnswerBytes 之间；轮次标识重复返回 ErrRoundExists。
② 每个用户同一时刻只能有一个未结束或部分成功的轮次，再开返回 ErrRoundActive；已完成或已终止的轮次不占用该位置。
③ AddPrompt 按提示序号递增追加，序号重复或跳号都返回 ErrSequenceOutOfOrder 并终止本轮，重复序号不归属任何提示；新增提示超过 BeginRound 声明的数量返回 ErrPromptBudget 并终止本轮。
④ 提示文本允许为空，空提示仍占一个序号，不按缺项处理；回显提示的回答只保留确认标记，不落原文。
转换与判定：
⑤ 回答必须等本轮全部提示下发后开始，提前提交返回 ErrInvalidRequest；回答按序号逐项对应，空回答合法并计为已答。
⑥ 序号小于等于已答数量的重复回答返回 ErrDuplicateAnswer 并终止；序号跳位返回 ErrSequenceOutOfOrder 并终止；序号小于 1 或超过声明数量返回 ErrPromptNotFound 并终止，回答数量不能多于提示数量。
⑦ 累计回答字节在轮次开始时封顶，追加回答会让总量超过预算时返回 ErrAnswerBudget，本轮终止且不保留任何已回答内容。
⑧ Confirm 只在全部提示都已答时进入完成态，确认数为提示总数；存在缺项时进入部分成功态，只保留已确认的提示，未回答项不得按空回答补齐。
⑨ 部分成功态不能开下一轮，也不能再补答，只能终止；终止后该用户的槽位释放，已回答内容一并丢弃。
⑩ 已完成、已终止或部分成功的轮次拒绝继续 AddPrompt、Answer 和 Pending，统一返回 ErrRoundClosed。
终态、快照与统计：
⑪ Stats 返回轮总数、完成数、部分成功数、终止数、已下发提示数、已确认回答数与累计字节；Snapshot 导出全部轮次、提示、回答、预算与状态，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot 且保持原状。

验收口径：应给出回答比提示少一项、重复序号、越预算三种输入后的轮次状态与保留计数，以及快照往返后部分成功轮次的提示与槽位结论。

硬约束：
- 并发/原子：越预算或错位的提交整轮终止且不保留部分回答；部分成功只保留已确认提示。
- 快照/恢复：轮次状态与用户槽位随快照完整往返。
- 确定性/顺序：回答数量与提示数量严格一致，序号只能逐个前进。
- 上限/预算：提示数与累计字节在轮次开始时封顶，不得边收边扩。

## 运行方式

```bash
go test ./...
```
