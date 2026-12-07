# batch66-go-safety-net-07

模块路径：`gsb/batch66-go-safety-net-07`
包名：`task`
实现文件：`cname_chain_resolver.go`
用例目录：`tests/`

## 题面

别名链每一跳都记录起点、终点、所属区与跳数，按已访问集合、查询开始时固定的深度上限与区域授权逐跳裁决；循环、超深、跨区未授权或终点类型不符都终止失败，不得返回中间别名。

失败边界：一条域名解析请求沿别名链连续跳转，最终没有应答：两个名称互相指向，解析一直占用资源；另一条链超过十几次跳转仍未被截断；还有一条链跨到未授权区域，返回的中间别名被下游当作最终结果缓存。攻击者可借构造的别名链消耗解析资源，或把查询引到非预期区域，绕过跨区授权策略。

实现位置：模块 `gsb/batch66-go-safety-net-07`，文件 `cname_chain_resolver.go`，包名 `task`，核心类型 `CnameChainResolver`。对外接口保持不变：NewCnameChainResolver(cfg ResolverConfig) *CnameChainResolver；Config() ResolverConfig；AddZone(name string, authorizedTargets []string) error；AddRecord(rec Record) error；Lookup(name string) (Record, bool)；ZoneOf(name string) (string, bool)；Resolve(name, queryType string) (ResolveResult, error)；Chain(name string) ([]ChainHop, error)；Stats() ResolverStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 区域名与记录名必须非空；区域标识大小写不敏感，存储时统一小写并去掉末尾的点；重复登记同一区域返回 ErrZoneExists。
② 记录必须声明所属区域，区域未登记返回 ErrZoneNotFound；名称必须落在区域内，类型只接受 A、AAAA 与 CNAME（大小写不敏感），名称为空、目标为空或类型未知返回 ErrInvalidInput。
③ 同名同类型只能有一条记录；CNAME 不能与 A 或 AAAA 同名共存；重复登记返回 ErrRecordExists；记录总数超过 MaxRecords 返回 ErrRecordBudget。
转换与判定：
④ ZoneOf 返回包含该名称的最具体已登记区域：按域名分段边界匹配，不能把 notalpha.test 当成 alpha.test 的子域；没有匹配返回 false。
⑤ Resolve 的查询类型只接受 A 与 AAAA，名称为空或类型为 CNAME 返回 ErrInvalidQuery；没有记录的中间名称返回 ErrNoRecord。
⑥ 直接命中地址记录时返回自身为终点，跳数为零；命中 CNAME 时逐跳前进，每一跳记录起点、终点、所属区域与深度，跳数从一递增。
⑦ 已访问名称再次出现即判定循环并返回 ErrLoopDetected，不得返回走过的中间名称；大小写不同的同一名称按同一名称处理。
⑧ 深度上限在查询开始时由 MaxDepth 确定，跳数超过上限返回 ErrDepthExceeded，不得中途放宽；恰好等于上限的链仍可完成。
⑨ 跨区跳转必须由当前区域的授权记录允许，未授权时返回 ErrCrossZoneDenied 且不返回中间结果；授权目标按区域名精确匹配。
⑩ 终点类型与查询类型不一致返回 ErrTerminalType，不得把其他地址记录当作答案；链中某一跳的目标为空视为失败，不得跳过该跳继续解析。
终态、快照与统计：
⑪ Chain 只返回起点到终点的别名跳转列表，不返回地址答案；直接命中地址记录时返回空列表。Stats 返回区域数、记录数、查询计数与失败次数，查询计数只统计 Resolve 调用。
⑫ 快照必须保留区域、授权关系、记录与计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时区域与记录不变。

验收口径：验收核对两级别名互指被判定为循环时的错误与跳数、别名跨到未授权区是否泄漏中间名称，以及恢复后同一查询的终点与跳数比对结果。

硬约束：
- 确定性/顺序：循环检测在访问每个名称时判定，任何输入都不得无限跳转。
- 上限/预算：深度上限在查询开始时固定，链长超过上限即失败关闭，不得边解析边放宽。
- 失败关闭：跨区目标只能由当前区域显式授权，未授权时不返回中间别名。
- 快照/恢复：区域、授权关系与记录随快照往返，恢复后 ZoneOf 与 Resolve 的结论必须和恢复前一致。

## 运行方式

```bash
go test ./...
```
