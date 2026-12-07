# batch66-go-safety-vuln-01

模块路径：`gsb/batch66-go-safety-vuln-01`
包名：`task`
实现文件：`json_schema_ref_guard.go`
用例目录：`tests/`

## 题面

模式引用只允许指向同一文档内的片段路径，外部引用在解析前拒绝；循环、深度与引用预算先于展开裁决，全部通过后才返回报告，缓存以文档摘要为键。

失败边界：Schema 校验服务处理带内部引用的漏洞样本时卡死，随后出现引用指向外部地址、解析器主动网络取回的情况；攻击者用嵌套引用让深度失控，单个文档展开出成千上万个节点，最终拖垮进程。

实现位置：模块 `gsb/batch66-go-safety-vuln-01`，文件 `json_schema_ref_guard.go`，包名 `task`，核心类型 `JsonSchemaRefGuard`。对外接口保持不变：NewJsonSchemaRefGuard(cfg RefGuardConfig) *JsonSchemaRefGuard；Config() RefGuardConfig；LoadDocument(documentID string, raw []byte) (string, error)；DigestOf(documentID string) (string, bool)；ResolveDocument(documentID string) (RefReport, error)；ResolveRef(documentID, ref string) (any, error)；Invalidate(documentID string) error；Refs(documentID string) []string；Stats() RefGuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 加载文档要求标识非空、内容为合法 JSON，否则返回 ErrInvalidRequest 或 ErrInvalidDocument；摘要按原始字节计算并返回，同一内容重复加载得到同一摘要。
转换与判定：
② 引用只允许 `#` 或以 `#/` 开头的文档内片段；带协议、外部文件名或在 `#` 之前还有内容的引用一律返回 ErrExternalRef，且不得发起取回。
③ 片段按 `/` 切段定位，遇到不存在的键、数组下标越界或穿过标量返回 ErrRefNotFound；段数超过上限返回 ErrBadPointer；转义写法按原样字符匹配，不额外解码。
④ 解析从文档根出发，对象中字符串型 `$ref` 只跟随该引用，不展开同级其他键；数组按元素顺序遍历，对象键按字典序遍历，保证解析顺序固定。
⑤ 每跟随一条引用算一层，根对象引用为第一层；层数超过上限返回 ErrDepthLimit，且不返回部分报告；空引用指向文档根只计一层，不重复展开。
⑥ 记录当前引用链，链上再次出现同一引用即判循环并返回 ErrRefCycle；同一引用在不同分支重复出现不计为循环。单文档解析到的引用总数超过上限返回 ErrRefBudget。
⑦ 全部引用解析通过后才返回报告；任何一条失败都整体拒绝，报告不写出，已加载文档与既有缓存保持不变。
⑧ 报告包含文档标识、摘要、引用条数、最大层数与按遍历顺序排列的每条引用及其目标片段路径；目标片段路径统一写成 `#/` 开头。
⑨ ResolveRef 解析单条引用并返回目标 JSON 节点；引用非法或目标不存在时返回对应错误，文档未加载返回 ErrDocumentNotFound。
终态、快照与统计：
⑩ 解析结果按摘要缓存：摘要不变时重复解析直接复用并计入命中；同一标识重新加载且内容变化时旧缓存作废，按新摘要解析。
⑪ Invalidate 移除文档与缓存，之后再解析或对未知文档 Invalidate 均返回 ErrDocumentNotFound；Refs 按字典序返回可达引用的去重列表，未知文档返回空；统计返回文档数、有缓存文档数、已解析引用数、被拒引用数、循环拒绝数、缓存命中数与未命中数。
⑫ 快照保留文档、摘要与解析缓存；恢复后同一摘要的解析仍可命中缓存，统计计数延续；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，失败时现有文档与缓存不变。

验收口径：给出外部引用被拒的返回、引用链回到已访问节点时的判定与同一摘要重复解析的缓存命中计数。

硬约束：
- 并发/原子：全部引用通过前不返回报告。
- 快照/恢复：快照保留文档、摘要与解析缓存，恢复后同一摘要仍可命中缓存。
- 确定性/顺序：引用只允许文档内片段，外部引用在解析前拒绝；同一摘要的解析结果与遍历顺序固定。
- 上限/预算：引用层数、单文档引用数与片段段数分别封顶。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
