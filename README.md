# batch66-go-safety-net-12

模块路径：`gsb/batch66-go-safety-net-12`
包名：`task`
实现文件：`policy_route_rule_arbiter.go`
核心类型：`PolicyRouteRuleArbiter`
用例目录：`tests/`

## 题面

规则按优先级与登记序号求值，第一条命中即终止；命中后只查该规则指定的表，表缺失按规则结论结束而不回退主表；任何一次查表只绑定一个规则集代际。

失败边界：同一个入接口上的报文在两次查表之间得到了不同结论：先登记的路由策略规则被后登记的规则顶掉，规则指定的表已经删除时，报文却悄悄落回主表；另一些报文命中了表里根本没有对应前缀的规则，结论既不拒绝也不可达。多张表被多个租户共用后，规则集的整体替换又让一部分查表看到旧规则、一部分看到新规则。

实现位置：模块 `gsb/batch66-go-safety-net-12`，文件 `policy_route_rule_arbiter.go`，包名 `task`，核心类型 `PolicyRouteRuleArbiter`。对外接口保持不变：NewPolicyRouteRuleArbiter(cfg RuleConfig) *PolicyRouteRuleArbiter；Config() RuleConfig；AddRule(rule PolicyRule) (int, error)；RemoveRule(seq int) error；Publish(rules []PolicyRule) (int, error)；Generation() int；InstallTable(id string, entries []TableEntry) error；RemoveTable(id string) error；Lookup(pkt PacketKey) (RouteVerdict, error)；Rules() []PolicyRule；TableIDs() []string；Stats() RuleStats；LastVerdict() RouteVerdict；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① AddRule 要求表标识非空、优先级非负、源前缀是合法网段、结论字段只取不可达或拒绝；不合法返回 ErrInvalidArgument，登记序号从 1 递增。
② 规则数超过 MaxRules 返回 ErrRuleBudget，全部规则声明的匹配域合计超过 MaxMatchDomains 返回 ErrDomainBudget，拒绝不改变现有规则。
转换与判定：
③ 规则按优先级升序求值，同优先级按登记序号升序；第一条命中的规则终止求值；同一优先级下先登记的规则先命中，后登记的规则不会覆盖它。
④ 规则只比较自己声明的匹配域：入接口、源前缀、报文标记；未声明的域不参与，声明的域必须全部匹配。
⑤ 命中规则的指定表不存在时，按该规则的结论字段给出不可达或拒绝，不回退主表，表缺失计数加一。
⑥ 命中规则的指定表存在但没有前缀匹配报文源地址时，结论为不可达并记无路由，同样不回退主表；表存在但没有任何条目时按不可达结束，不回退主表。
⑦ 没有任何规则命中时才使用主表：主表缺失返回不可达并记主表缺失，主表无匹配前缀返回不可达。
⑧ InstallTable 要求标识非空、每个前缀合法且下一跳非空；重复标识返回 ErrTableExists，表数超过 MaxTables 返回 ErrTableBudget；空表合法。
⑨ RemoveRule 与 RemoveTable 对未知标识分别返回 ErrRuleNotFound 与 ErrTableNotFound；删除只影响之后的查表。
⑩ Publish 整体替换规则集并按传入顺序分配 1 到 n 的登记序号，代际号加一；任何一条规则不合法则整次替换失败，原规则集不变。
终态、快照与统计：
⑪ 每次查表固定使用一个规则集快照与当时的表引用，替换或删除不会改变已经开始的那次查表结论；规则集替换期间入接口名消失时，本次查表仍按快照里的规则匹配，不因名称失效报错。
⑫ 审计计数包括规则数、表数、查表数、规则命中、主表回退、表缺失、不可达与拒绝；快照保留代际、规则、表与计数，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot。

验收口径：验收结论要给出同一报文在规则优先级与表缺失两种情形下的结论、整体替换前后的代际与规则序号，以及主表回退计数。

硬约束：
- 并发/原子：规则集替换与查表快照绑定在同一次加锁内完成，一次查表只看一个代际。
- 顺序：规则求值顺序固定为优先级与登记序号，命中即终止。
- 上限/预算：规则数、匹配域数与表标识数都必须封顶，超过即失败关闭。
- 确定性：同一输入在任意调用顺序下结论一致，表内按最长前缀确定下一跳。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch66-go-safety-net-12"`。
