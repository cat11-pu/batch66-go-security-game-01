# batch66-go-safety-net-02

模块路径：`gsb/batch66-go-safety-net-02`
包名：`task`
实现文件：`flowspec_rule_arbiter.go`
用例目录：`tests/`

## 题面

流规范规则在登记与裁决时必须始终满足同一组不变量：匹配成分按登记顺序出现，每条规则恰好一个生效处置，重定向与限速只引用已登记目标；重叠规则按优先级与具体度唯一裁决，无法唯一裁决、预算越界或动作冲突都必须使整条规则被拒绝，不得任选一条继续。

失败边界：同一段流量在两条重叠的流规范规则之间来回变化处置结论：有时按高优先级规则丢弃，有时被低优先级规则限速，流量被放行后又触发告警，同一流量键连续两次查询得到的处置也可能不同；另一些规则在登记时没有被拒绝，直到裁决时才暴露成分乱序与限速值越界。根因是匹配成分的顺序、数值操作符、处置唯一性与目标登记没有被一次性核对。

实现位置：模块 `gsb/batch66-go-safety-net-02`，文件 `flowspec_rule_arbiter.go`，包名 `task`，核心类型 FlowspecRuleArbiter。对外接口保持不变：NewFlowspecRuleArbiter(cfg ArbiterConfig) *FlowspecRuleArbiter；Config() ArbiterConfig；SetNow(now int64)；RegisterTarget(id string, maxRate uint64) error；RemoveTarget(id string) error；AddRule(rule FlowRule) error；RemoveRule(id string) error；ValidateRule(rule FlowRule) error；Decide(key FlowKey) (Decision, error)；Rules() []RuleSummary；Stats() ArbiterStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 目标标识必须非空、登记上限必须为正且不超过全局上限，否则返回 ErrInvalidRequest 或 ErrRateBudget；重复登记、删除未登记目标分别返回 ErrTargetExists、ErrTargetNotFound。
② 规则标识非空且唯一，优先级在 0 到 10000 之间；空标识、越界优先级或空成分列表返回 ErrInvalidRequest，重复规则返回 ErrRuleExists，删除未登记规则返回 ErrRuleNotFound。
转换与判定：
③ 匹配成分必须按登记顺序出现：目的前缀、源前缀、协议、端口、报文长度；未知成分、重复成分或乱序整条拒绝并返回 ErrComponentOrder。
④ 前缀成分只接受 IPv4 网段，前缀长度在 0 到 32 之间；非法网段或 IPv6 网段返回 ErrInvalidComponent。
⑤ 数值成分支持精确值、大于等于、小于等于、大于、小于与闭区间；无法解析、区间反向或超出 0 到 65535 返回 ErrInvalidComponent。
⑥ 协议成分只接受 tcp、udp、icmp；单条成分携带多个值时按任一命中处理。
⑦ 每条规则必须正好携带一个处置；丢弃与限速并存、零个或多个处置都返回 ErrActionConflict；重定向与限速必须引用已登记目标，否则返回 ErrTargetNotFound。
⑧ 限速值必须在 1 到该目标登记上限之间，越界返回 ErrRateBudget；丢弃与标记不得携带目标或限速值。
⑨ 成分数量与规则总数受登记上限约束，超限返回 ErrComponentBudget 或 ErrRuleBudget，已登记规则不受影响。
⑩ 裁决按优先级高者胜；同优先级下具体度按匹配成分数量高者胜；同优先级同具体度且同时命中时返回 ErrArbitrationConflict，不得任选一条。
⑪ 数值操作符的闭区间包含端点、开区间不包含端点；规则到期后不再参与裁决，此前缓存的裁决结论也不得沿用。
终态、快照与统计：
⑫ 并发裁决必须确定且计数准确；快照保留目标、规则、到期时刻与计数，恢复后判定不变；空或损坏快照返回 ErrBadSnapshot 且状态不变。

验收口径：验收时需给出同优先级重叠规则的裁决结论、成分乱序与限速越界的拒绝理由，以及快照恢复后同一流量键的裁决结果。

硬约束：
- 并发/原子：并发裁决与统计必须原子。
- 快照/恢复：规则与计数必须随快照往返。
- 确定性/顺序：成分顺序是登记顺序，乱序与重复一律整条拒绝；单条规则只能有一个生效处置。
- 上限/预算：限速值与目标上限、成分数与规则总数都是失败关闭的预算。

## 运行方式

```bash
go test ./...
```
