# batch66-go-safety-net-03

模块路径：`gsb/batch66-go-safety-net-03`
包名：`task`
实现文件：`router_advert_guard.go`
用例目录：`tests/`

## 题面

路由通告的准入必须始终维持来源与入端口优先、逐项自洽的不变量：只有信任端口上来自链路本地地址、跳数等于规定上限、标志与前缀自洽的通告才能被接受；任何一项不符都必须丢弃并留下带原因的记录，接受与丢弃的结论不得随处理顺序变化。

失败边界：一条路由通告从非信任端口进入后，主机把默认路由指向了一个不可达的邻居；另一些通告的跳数被网关递减后仍然被接受，前缀长度越过单播范围也没有被拒绝。同一前缀在不同端口之间来回出现时，归属判定也随处理顺序变化，审计事件无法还原当时的准入依据；根因是来源、入端口、跳数、标志、路由偏好与前缀信息没有逐项核验，接受与丢弃的结论也没有留下可追溯的记录，无法据此界定责任边界。

实现位置：模块 `gsb/batch66-go-safety-net-03`，文件 `router_advert_guard.go`，包名 `task`，核心类型 RouterAdvertGuard。对外接口保持不变：NewRouterAdvertGuard(cfg GuardConfig) *RouterAdvertGuard；Config() GuardConfig；SetNow(now int64)；TrustPort(port string) error；RevokePort(port string) error；RegisterPrefix(cidr, port string) error；UnregisterPrefix(cidr string) error；ValidateAdvert(advert RouteAdvert) error；Process(advert RouteAdvert) (AdvertRecord, error)；Accepted(port string) []AdvertRecord；Discarded(port string) []AdvertRecord；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 端口信任：标识为空返回 ErrInvalidRequest，重复信任返回 ErrPortExists，撤销未信任端口返回 ErrPortNotFound。
② 前缀登记：只接受合法 IPv6 单播网段，登记端口必须已信任，否则返回 ErrPortNotFound；同一前缀登记给不同端口返回 ErrPrefixOwned；撤销未登记前缀返回 ErrPrefixNotFound。
转换与判定：
③ 来源：源地址必须是链路本地地址，无法解析返回 ErrInvalidRequest，非链路本地返回 ErrSourceNotLinkLocal。
④ 入端口：只有信任端口上的通告才进入后续检查，未信任端口返回 ErrUntrustedPort。
⑤ 跳数：必须等于协议规定的上限，低于或高于上限都返回 ErrHopLimit。
⑥ 标志：管理标志为真时必须至少携带一条前缀，否则返回 ErrFlagConflict；管理与其他标志的其余组合按各自含义解释，不因组合本身判无效。
⑦ 路由偏好：只接受 0 到 2，保留值与负值返回 ErrPreference。
⑧ 前缀长度：必须在 1 到 64 之间，越界返回 ErrPrefixLength；同一通告内重复前缀返回 ErrPrefixDuplicate。
⑨ 前缀时间：有效时长必须为正，首选时长不得为负且不得超过有效时长，否则返回 ErrPrefixTiming。
⑩ 前缀上限：单条通告携带的前缀数不得超过 MaxPrefixesPerAdvert，超限返回 ErrPrefixBudget。
⑪ 前缀归属：与登记给其他端口的前缀相同则返回 ErrPrefixConflict；同一前缀不同路由偏好的重复通告以较高偏好为准，低偏好不得覆盖已有结论。
终态、快照与统计：
⑫ 记录：接受与丢弃都写入记录，序号从 1 开始单调递增，接受记录的原因文本为空、丢弃记录必须带原因；计数按处理次数累加，与保留条数无关；每端口记录条数受 MaxRecordsPerPort 约束，超出后保留最新；未携带前缀信息的通告按合法通告处理；并发处理不得丢失记录；快照保留信任端口、登记前缀、记录与计数，空或损坏快照返回 ErrBadSnapshot 且状态不变。

验收口径：验收时需给出非信任端口与递减跳数两种通告的拒绝理由、前缀冲突的归属判定，以及快照恢复后同一通告的准入结论。

硬约束：
- 并发/原子：并发处理的序号与计数必须原子。
- 快照/恢复：信任端口、登记前缀与记录必须随快照往返。
- 确定性/顺序：来源与入端口必须在最前核对，未通过者不得进入前缀检查。
- 上限/预算：每端口记录数与前缀数受上限约束，超出按最新保留。

## 运行方式

```bash
go test ./...
```
