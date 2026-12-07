# batch66-go-safety-vuln-09

模块路径：`gsb/batch66-go-safety-vuln-09`
包名：`task`
实现文件：`chunk_manifest_verifier.go`
用例目录：`tests/`

## 题面

清单声明的分块数、分块长度、逐块摘要与按序拼接的根摘要必须始终一致，根摘要必须与已登记的签名绑定一致后才允许组装文件；任一分块或绑定环节不一致都整次拒绝，不产出部分内容。

失败边界：同一份文件在两个接收节点上被还原成不同内容：一个节点按清单顺序把分块拼好就接受了文件，另一个节点发现根摘要与签名从未绑定却仍然放行；还有一次，清单声明的分块总数少了一块，而分块数组里多出一条未被引用的条目，接收端没有察觉。

实现位置：模块 `gsb/batch66-go-safety-vuln-09`，文件 `chunk_manifest_verifier.go`，包名 `task`，核心类型 `ChunkManifestVerifier`，负责清单解析、逐块摘要校验、连续覆盖检查、根摘要推导与签名绑定，是整个接收链路的防护起点。对外接口保持不变：NewChunkManifestVerifier(cfg VerifyConfig) *ChunkManifestVerifier；Config() VerifyConfig；ParseManifest(data []byte) (Manifest, error)；ValidateManifest(m Manifest) error；VerifyChunk(m Manifest, index int, payload []byte) error；FetchAndVerify(m Manifest, fetch Fetcher) (VerifyResult, error)；Assemble(m Manifest, fetch Fetcher) ([]byte, error)；BindSignature(rootDigest, signature string) error；BoundSignature() (string, string, bool)；Stats() VerifyStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 清单载荷为空、JSON 无法解析、字段缺失或摘要不是 64 位小写十六进制时返回 ErrBadManifest，不留下解析计数。
② 声明的分块总数必须等于按文件总长与固定块大小向上取整推导的数量，分块数组长度也必须等于该数量；分块数组多出未被引用的条目属于同一种不一致，返回 ErrChunkCountMismatch。
转换与判定：
③ 分块序号必须从 0 开始连续覆盖；出现缺口、重叠、重复序号或乱序返回 ErrChunkCoverage，并停止后续取回。
④ 除最后一块外，每块声明长度必须等于固定块大小；最后一块可短于固定块大小，但其长度必须等于文件总长减去前面各块长度之和，否则返回 ErrChunkLength。
⑤ 每块取回后立即按清单摘要校验：长度不符返回 ErrChunkLength，摘要不符返回 ErrChunkDigest，该块内容不得进入组装缓冲。
⑥ 摘要不符时只再次取回当前这一块，已通过的块不得重复取回；单块取回次数受 MaxFetchAttempts 限制，超过返回 ErrFetchLimit 并让整次校验失败。
⑦ 全部分块通过后，按序号把各块摘要文本首尾相接，对整个拼接串再取一次 SHA-256 作为根摘要；与清单声明不一致返回 ErrRootDigest。
⑧ 根摘要必须与 BindSignature 登记的根摘要完全一致且签名载荷非空；根摘要不一致、未登记或签名载荷为空返回 ErrRootSignature。
⑨ 分块数与单块长度不得超过 MaxChunks 与 MaxChunkSize；超限返回 ErrLimitExceeded，非正配置表示不限制。
⑩ 根摘要与签名绑定都通过之前，Assemble 不返回任何可用字节；任一步失败都必须返回空结果，不能只返回部分分块。
终态、快照与统计：
⑪ 快照必须保留配置、签名绑定与统计；恢复后绑定继续生效，畸形快照返回 ErrBadSnapshot，现有绑定与统计保持不变。
⑫ Stats 返回解析、接受、拒绝与取回计数；FetchAndVerify 的结果给出块数、本次取回次数、根摘要与签名。

验收口径：验收时要交回一份清单的判定记录：每块的取回次数、实际推导的根摘要、接受或拒绝的原因；并给出签名绑定不一致时 Assemble 的返回结果。

硬约束：
- 顺序：分块按序号连续覆盖，任何缺口或重叠都失败关闭。
- 原子性：根摘要与签名绑定通过前不组装可用文件。
- 上限：分块数、单块长度与取回次数全部封顶。
- 确定性：同一清单与同一分块内容重复校验必须得到相同根摘要与相同结论。

## 运行方式

```bash
go test ./...
```
