# batch66-go-safety-vuln-02

模块路径：`gsb/batch66-go-safety-vuln-02`
包名：`task`
实现文件：`zip_entry_layout_guard.go`
用例目录：`tests/`

## 题面

中央目录是压缩包条目的唯一权威，写出任何内容前必须完成一致性、范围、重叠、名字与解压预算裁决，任一步失败即拒绝整包且不产出条目内容。

失败边界：漏洞扫描用的解压服务处理攻击者构造的压缩包时，中央目录名字与本地头名字不一致，却仍写出了部分条目；两条目数据区重叠，解压后同一段字节被当成两个文件落盘；还有条目声明极小压缩长度却要解压出巨大内容，直接把磁盘写满。

实现位置：模块 `gsb/batch66-go-safety-vuln-02`，文件 `zip_entry_layout_guard.go`，包名 `task`，核心类型 `ZipEntryLayoutGuard`。对外接口保持不变：NewZipEntryLayoutGuard(cfg ZipGuardConfig) *ZipEntryLayoutGuard；Config() ZipGuardConfig；Inspect(img ArchiveImage) (LayoutReport, error)；CheckName(name string) error；CheckConsistency(img ArchiveImage) ([]string, error)；CheckOverlaps(img ArchiveImage) (int, error)；CheckBudget(img ArchiveImage) (LayoutReport, error)；Plan() []EntryPlan；Stats() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求条目数、单条目解压长度、总解压长度、名字段数上限为正，压缩比上限不小于一；配置非法时 Inspect 返回 ErrInvalidConfig。
② 归档要求文件长度为正、中央目录偏移落在文件内、条目数在一到上限之间，否则返回 ErrBadArchive；这些检查先于任何条目读取完成。
转换与判定：
③ 中央目录是条目权威：每个中央条目按头部偏移找到唯一本地头，找不到或找到多条返回 ErrEntryMismatch；名字、压缩方法与标志位任一不一致同样返回 ErrEntryMismatch 并拒绝整包。
④ 本地头名字长度为零时以中央目录名字为准；本地头排列顺序不参与判定，处理顺序与首个失败原因由中央目录顺序决定，同一归档重复检查得到同一结论。
⑤ 条目数据区必须满足偏移非负、压缩长度非负、偏移加压缩长度不超过文件长度，否则返回 ErrEntryOutOfRange。
⑥ 任意两条目的数据区不得重叠，出现重叠返回 ErrEntryOverlap 并给出重叠对数；判定与条目顺序无关。
⑦ 条目名要求非空、不得以斜杠开头、不得含反斜杠、不得出现盘符前缀、空段、当前段或上级段，段数不得超过上限，违反返回 ErrUnsafeName；同名条目返回 ErrDuplicateName。
⑧ 单条目解压长度、总解压长度或总解压与总压缩长度之比超过上限，返回 ErrBudgetExceeded；总压缩长度为零而存在解压内容时按超限处理。
终态、快照与统计：
⑨ 全部检查通过才生成条目计划与报告；任何一步失败都不写出条目内容，保留上一次成功计划不变。
⑩ 报告包含条目数、总压缩长度、总解压长度、压缩比、重叠对数与按中央目录顺序的名字列表；计划包含每个条目的名字、数据偏移、压缩长度与解压长度。
⑪ 带加密标志的条目照常参与布局检查，不解密也不要求口令；统计返回检查次数、接受次数、拒绝次数、接受条目数、重叠拒绝数与预算拒绝数。
⑫ 快照保留计划与统计，恢复后计划逐项一致；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，失败时计划与统计不变。

验收口径：给出本地头与中央目录不一致的拒绝结论、数据区重叠的条目对与压缩比超限时的失败位置。

硬约束：
- 并发/原子：全部条目核对通过前不写出任何内容。
- 快照/恢复：失败检查不得覆盖上一次成功计划，快照往返后计划与统计逐项一致。
- 确定性/顺序：同一归档重复检查得到相同条目集合与首个拒绝原因。
- 上限/预算：条目数、单条目解压长度、总解压长度与压缩比分别封顶。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
