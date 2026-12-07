# batch66-go-safety-net-06

模块路径：`gsb/batch66-go-safety-net-06`
包名：`task`
实现文件：`push_reply_allowlist.go`
用例目录：`tests/`

## 题面

下发的每个选项都要通过键白名单、取值类型、单值计数、前缀与域名服务器范围核验，整份合法才原子生效；任一项不符即整条作废，落地失败不得残留已生效项。

失败边界：下发的隧道配置在本端只被部分接受：未登记选项被静默跳过，同一个单值选项出现两次时取了最后一个值，越界路由前缀仍进入转发表，指向未登记地址的域名服务器也被采用。转发表与下发方预期不一致，部分流量绕过既定防护策略；配置落地中途失败后，已生效的前半段选项仍留在转发表里，没有整体撤销。

实现位置：模块 `gsb/batch66-go-safety-net-06`，文件 `push_reply_allowlist.go`，包名 `task`，核心类型 `PushReplyAllowlist`。对外接口保持不变：NewPushReplyAllowlist(cfg PushConfig) *PushReplyAllowlist；Config() PushConfig；RegisterOption(spec OptionSpec) error；RegisterPrefix(prefix string) error；RegisterResolver(addr string) error；Parse(payload string) ([]Option, error)；Validate(options []Option) error；Apply(payload string) (ApplyResult, error)；Current() PushState；Revision() int；Stats() PushStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 选项键非空且不含空白或等号；重复登记同一键返回 ErrOptionExists；KindUint 的 MinUint 大于 MaxUint 或取值类型未知返回 ErrInvalidOption。
② RegisterPrefix 与 RegisterResolver 只接受合法输入，重复登记同一值视为成功，非法输入返回 ErrInvalidOption。
转换与判定：
③ Parse 按行解析跳过空行与以 # 开头的行；每行以第一个等号分隔键和值，缺少等号、键为空或整份载荷没有任何选项返回 ErrInvalidConfig。
④ Validate 要求每个键都已登记，未登记键返回 ErrOptionNotFound；名称相近但未登记的键同样视为未登记，不得按前缀或相似名放行。
⑤ 单值键出现两次即返回 ErrDuplicateSingle，即使两次值相同也不得取最后一个；多值键可重复出现，值按出现顺序拼接。
⑥ KindUint 的值必须是十进制整数且落在登记区间内，KindBool 只接受 true 与 false，KindString 不得为空，否则返回 ErrInvalidValue；字符串值内逗号与等号按原样保留，不参与列表切分。
⑦ 前缀列表逐项解析为网络前缀，必须已掩码规范化且落在已登记前缀内；未规范化返回 ErrInvalidValue，越界返回 ErrPrefixOutOfRange。
⑧ 域名服务器列表逐项比对登记集合，不在集合内返回 ErrResolverNotAllowed；列表项为空返回 ErrInvalidValue。
⑨ 路由项总数超过 MaxRoutes 或域名服务器项总数超过 MaxResolvers 返回 ErrOverBudget，预算按声明列表项计数。
终态、快照与统计：
⑩ Apply 只有在解析、校验与落地全部成功后才发布新状态并把 Revision 加一；任何一步失败都返回对应错误，已生效配置与 Revision 保持不变，拒绝计数加一。
⑪ 落地阶段按登记顺序逐项写入，整批编码体积超过 MaxStateBytes 视为落地失败并撤销本批写入，不得保留部分选项；Current 返回上次成功应用的完整配置，选项、路由与域名服务器按载荷声明顺序排列，重复应用同一载荷时 Revision 递增。
⑫ Snapshot 保存已应用配置与 Revision；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时现有配置不变；Stats 返回选项数、路由数、域名服务器数、当前版本与拒绝次数。

验收口径：验收核对未登记键与重复单值键使整条配置作废的证据、越界前缀被拒绝时的 Revision 值，以及两次应用后 Current 中路由顺序的比对结果。

硬约束：
- 并发/原子：Apply 必须原子地替换上一版配置，并发调用下 Revision 单调递增且 Current 不会看到半批选项。
- 快照/恢复：落地中途失败必须回到应用前的完整配置，不得留下部分写入。
- 确定性/顺序：路由与域名服务器按声明顺序保留，相同载荷在任意调用顺序下得到相同视图。
- 上限/预算：路由数、域名服务器数与整批编码体积受登记上限约束，超限即失败关闭。

## 运行方式

```bash
go test ./...
```
