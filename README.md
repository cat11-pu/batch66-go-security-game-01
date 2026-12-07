# batch66-go-safety-sys-13

模块路径：`gsb/batch66-go-safety-sys-13`
包名：`task`
实现文件：`audit_exe_identity_binder.go`
用例目录：`tests/`

## 题面

规则与可执行文件的绑定以设备号、inode 号与代际三元组为准，路径只作记录；匹配只比较身份，文件被替换后旧规则立即失效，单次匹配固定一个代际快照。

失败边界：审计规则原先按可执行文件路径登记，攻击者把文件替换成另一个二进制后，旧规则仍在同一路径命中，审计事件被错误放行；运维把同一文件硬链接到另一条路径后，规则与事件的归属也对不上。

实现位置：模块 `gsb/batch66-go-safety-sys-13`，文件 `audit_exe_identity_binder.go`，包名 `task`，核心类型 `AuditExeIdentityBinder`。对外接口保持不变：NewAuditExeIdentityBinder(cfg BinderConfig) *AuditExeIdentityBinder；Config() BinderConfig；Bind(ruleID, path string, id ExeIdentity) error；ReplaceIdentity(path string, next ExeIdentity) (int, error)；Rebind(ruleID string, id ExeIdentity) error；Rule(ruleID string) (AuditRule, bool)；RulesFor(id ExeIdentity) []string；Match(ev AuditEvent) (MatchReport, error)；Stats() BinderStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 绑定要求规则标识与路径非空，设备号、inode 号、代际都为正；不满足返回 ErrInvalidRequest。重复规则标识返回 ErrRuleExists。
② 同一身份可绑定多条规则，同一规则只允许一条绑定；每个身份的规则数受上限约束，超过返回 ErrIdentityRuleLimit。
③ 绑定表总条数受上限约束，超过返回 ErrBindingBudget；每次变更产生新代际，代际总数受上限约束，超过返回 ErrGenerationBudget。
转换与判定：
④ 匹配只比较事件身份与规则身份的设备号、inode 号与代际，三个字段全部相同才命中；路径相同但身份不同必须不命中，并给出身份不一致原因。
⑤ 已失效的绑定不参与命中，返回绑定失效原因；匹配结果逐条列出每个规则的结论与命中总数。
⑥ ReplaceIdentity 把一个路径上的旧身份替换为新身份，把该路径上身份与新旧身份都不相同的规则标记为失效并记录原因，返回本次新失效的规则条数；新旧身份相同返回 ErrSameIdentity，路径上没有绑定返回 ErrIdentityNotFound。
⑦ Rebind 把一条规则重新绑定到给定身份并清除失效原因；规则不存在返回 ErrRuleNotFound，身份非法返回 ErrInvalidRequest；重复绑定到同一身份视为成功。
⑧ Rule 返回单条绑定的规则标识、路径、身份、绑定代际、有效标记与失效原因；RulesFor 只返回给定身份下有效的规则标识，按字典序排列。
⑨ 事件缺少事件标识或路径返回 ErrInvalidRequest；身份不可读的事件按不命中处理，不回退到路径比较，并计入缺失身份计数。
⑩ 绑定表的代际替换与匹配快照必须一步完成：单次匹配只能看到一个代际的绑定集合，并发绑定与匹配不得返回半新半旧的结果。
终态、快照与统计：
⑪ 统计返回规则数、有效规则数、失效规则数、身份数、当前代际数、缺失身份事件数与累计失效数。
⑫ 快照保留规则、路径、身份、有效标记、失效原因与代际；恢复后下一次变更必须从原有代际继续加一，不得回到初始代际，失效标记也不得清除。同一 inode 经硬链接出现在多条路径时，绑定归属按登记时的路径记录，新增链接不改变已有绑定。代际回绕后以当前代际为准，回绕前的旧绑定不得复活。Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，失败时绑定表不变。

验收口径：给出文件替换前后同一路径的匹配结论、路径相同身份不同时的原因码，以及失效规则重新绑定后的命中变化。

硬约束：
- 并发/原子：代际替换与匹配快照一步完成。
- 快照/恢复：快照往返后有效标记、失效原因与代际连续。
- 确定性/顺序：匹配结果只由身份比较决定，路径不参与判定。
- 上限/预算：每身份规则数、绑定表规模与代际数分别封顶。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
