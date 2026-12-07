# batch66-go-safety-other-02

模块路径：`gsb/batch66-go-safety-other-02`
包名：`task`
实现文件：`audit_chain_segment_sealer.go`
用例目录：`tests/`

## 题面

审计事件必须以连续序号追加并绑定前一条事件哈希，段在事件数或字节数触顶或显式封存时计算段根并链接前段根，截断只能落在已封存段边界，恢复重放时给出首个坏序号。

失败边界：审计服务重启后，两条不同业务线的事件被拼进同一段，段根只按条数计算，前段根没有进入摘要；已封存段内一条事件被改动后链头保持不变，恢复流程仍把整条链判为健康；调用方要求截断到最近封存点，实现却删掉开放段里的半条事件，后续序号从缺口继续追加。

实现位置：模块 `gsb/batch66-go-safety-other-02`，文件 `audit_chain_segment_sealer.go`，包名 `task`，核心类型 `AuditChainSegmentSealer`。对外接口保持不变：NewAuditChainSegmentSealer(cfg ChainConfig) *AuditChainSegmentSealer；Config() ChainConfig；Append(seq int64, payload string) (AppendResult, error)；Seal() (SealResult, error)；TruncateTo(afterSeq int64) (TruncateResult, error)；Prove(seq int64) (EventProof, error)；Verify() []VerifyIssue；VerifyLog(events []Event) []VerifyIssue；Segments() []SegmentInfo；Events() []Event；Head() string；Stats() ChainStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 事件从序号一开始连续追加，非正返回 ErrInvalidSeq，跳号返回 ErrSeqGap，相同或回退返回 ErrDuplicateSeq。
② 载荷不得为空，空串返回 ErrEmptyPayload；同一载荷摘要再次登记返回 ErrDuplicateEvent，且不推进序号。
③ 事件哈希为序号大端八字节、前事件哈希六十四字节文本与载荷字节拼接后的 SHA-256 十六进制，首条前哈希为六十四个零。
转换与判定：
④ 段内事件数达到 MaxSegmentEvents，或再加入会超过 MaxSegmentBytes 时自动封存并新开一段；单条载荷超过段字节上限返回 ErrEventTooLarge。
⑤ 显式封存只关闭当前开放段：空段返回 ErrEmptySegment，不产生空段也不改变链头，空段根不予定义。
⑥ 段根为段序号大端八字节、前段根六十四字节文本与段内各事件哈希文本顺序拼接后的 SHA-256，首段前段根为六十四个零。
⑦ 链头为最后一个已封存段的段根，无封存段时全零；Prove 返回事件所属段与段根，开放段段根为空，未知序号返回 ErrSeqNotFound。
⑧ 同序号并发追加与封存只能有一个成功，失败方返回 ErrDuplicateSeq 或 ErrLimitExceeded，拒绝计数增加而链状态不变。
⑨ 事件总数、段字节与段数分别受 MaxEvents、MaxSegmentBytes、MaxSegments 封顶，越界追加在写入前返回 ErrLimitExceeded。
终态、快照与统计：
⑩ TruncateTo 只接受已封存段末序号，丢弃其后事件与段并让链头回退到该段根；落在开放段返回 ErrOpenSegment，非段末返回 ErrNotSealedBoundary。
⑪ VerifyLog 先校验序号、前哈希与事件哈希，再校验段根和链头，只报首个不符项的序号、段与原因；开放段不参与段根与链头校验。
⑫ Snapshot 以 JSON 保存配置、事件、段信息、链头、开放段与统计且字节确定，统计至少含事件数、段数、追加数、封存数、拒绝数与截断数；Restore 校验后整体替换，畸形返回 ErrBadSnapshot，不符返回带首个坏序号与段的 ErrTampered。

验收口径：验收需说明中间事件被改动后的首个坏序号与所在段、截断到已封存边界后的链头与保留事件数，以及同序号并发追加的胜出次数。

硬约束：
- 并发/原子：同序号追加与封存只能有一个成功，失败不留半条事件。
- 快照/恢复：事件、段根、链头、开放段与统计往返一致，篡改返回首个坏序号。
- 确定性/顺序：同一事件序列必须得到同一事件哈希、段根与链头。
- 上限/预算：事件数、段字节数与段数全部封顶，超限失败关闭。

## 运行方式

```bash
go test ./...
```
