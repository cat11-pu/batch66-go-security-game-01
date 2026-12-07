# batch66-go-game-dev-17

模块路径：`gsb/batch66-go-game-dev-17`
包名：`task`
实现文件：`patrol_route_replanner.go`
用例目录：`tests/`

## 题面

可见性变化只作废跨过该边的未走段，当前节点与已走前缀固定；重规划按每帧预算分帧推进，旧代际结果与请求不写回；同一路点只允许放弃一次。

失败边界：巡逻代理走过第二个路点后一扇门关闭，整条路线从起点重建，代理掉头沿已走段往回走；重规划未完成时门又被打开，新旧两批扩展节点被拼接，代理半路横向跳到一条从未规划的边上；某路点长期不可达时，代理原地反复记录跳过，锚点连续前移，后续路点全部丢失。

实现位置：模块 `gsb/batch66-go-game-dev-17`，文件 `patrol_route_replanner.go`，包名 `task`，核心类型 `PatrolRouteReplanner`，负责可见边登记、代际发布、分帧重规划、旧代际拒写与放弃账。对外接口保持不变：NewPatrolRouteReplanner(cfg PatrolConfig) *PatrolRouteReplanner；Config() PatrolConfig；AddEdge(a, b string) error；SetEdgeVisible(a, b string, visible bool) error；PublishRoute(agentID string, waypoints []string) (int, error)；Replan(agentID string) (ReplanResult, error)；SubmitExpansion(agentID string, generation int, nodes []string) error；PublishPlan(agentID string, generation int) error；UpdateWaypoint(agentID string, generation int, index int, waypoint string) error；Advance(agentID string) (PatrolProgress, error)；Linger(agentID string) (LingerResult, error)；Progress(agentID string) (PatrolProgress, error)；Stats() PatrolStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 边端点非空且不相同，重复登记同一无向边视为成功；可见性变更只接受已登记边，未知边返回 ErrUnknownEdge 且不标记路线。
② PublishRoute 要求代理标识非空、路点至少两个且非空；首个路点为当前节点，已走前缀包含首个路点，下一目标为第二个路点，代际从 1 开始。
转换与判定：
③ 每次 PublishRoute 或 PublishPlan 都递增该代理路线代际；携带旧代际的扩展结果、发布请求与路点更新一律返回 ErrStaleGeneration 且不得写入状态，已算到目标的旧代际结果也须整体丢弃。
④ Replan 从当前节点沿可见边向目标扩展，每次最多扩展 ExpandBudget 个节点；预算用完未达目标返回 expanding，到达返回 ready，搜索穷尽返回 no_path，重规划不改变代际。
⑤ 扩展后继按节点标识字典序选择，同图同预算下多次执行结果一致；只有 PublishPlan 成功才递增代际。
⑥ PublishPlan 要求代际等于当前且待发布路径已到达目标；代际不符返回 ErrStaleGeneration，路径未就绪返回 ErrPlanIncomplete，两者都不递增代际。
⑦ SubmitExpansion 只接受当前代际扩展节点，节点数超过 ExpandBudget 返回 ErrExpandBudget；包含已走前缀中的路点返回 ErrWalkedPrefix。
⑧ UpdateWaypoint 只能替换未走到的路点；索引小于已走数返回 ErrWalkedPrefix，代际不符返回 ErrStaleGeneration，越界返回 ErrInvalidRequest。
⑨ Advance 沿已发布路径每次前进一节点，到达目标路点时计入已走前缀并推进目标；未发布路径返回 ErrPlanIncomplete，走完返回 ErrRouteComplete。
⑩ 可见性变化只把跨过该边的未走段标脏；当前节点与已走前缀保持不变，未受影响代理不标脏，整条路线重建视为错误。
⑪ Linger 在累计滞留不超过 LingerFrames 时返回 waiting；超过阈值先做相邻侧移探测，侧移次数受 MaxSideSteps 限制；仍无进展且该路点未放弃过时放弃该路点、记入跳过账并移锚到下一路点；同一路点只允许放弃一次，放弃后再滞留只能侧移，放弃总数超过 MaxAbandons 返回 ErrAbandonBudget 且不改变锚点。
终态、快照与统计：
⑫ 快照保留边可见性、代际、当前节点、已走前缀、待发布扩展、跳过账与滞留计数；恢复后代际从原值继续递增，跳过账不得丢失；Restore 拒绝空载荷与不可识别载荷并返回 ErrBadSnapshot；Config 返回构造时预算参数。

验收口径：给出关门后仍保留的已走前缀、重规划跨两帧的扩展节点数与路点放弃后的锚点位置。

硬约束：
- 并发/原子：已走前缀与当前节点不可改写，只允许替换未走段。
- 确定性/顺序：代际单调递增，旧代际结果与发布请求一律丢弃。
- 上限/预算：每帧节点扩展数、路点侧移与放弃次数都有硬上限。

## 运行方式

```bash
go test ./...
```
