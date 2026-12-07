# batch66-go-safety-vuln-03

模块路径：`gsb/batch66-go-safety-vuln-03`
包名：`task`
实现文件：`cbor_indefinite_guard.go`
用例目录：`tests/`

## 题面

不定长容器只能由断点按后进先出关闭，映射键必须是定长标量，类型标号只接受登记集合内的数值，嵌套、分块与解码字节受预算约束，失败整体拒绝且不产出部分对象。

失败边界：协议网关的防护层收到一段不定长编码的字节流后崩溃：分块字符串没有正确以断点收尾，映射中出现了重复键，还有一个负载带未登记的类型标号却因为可以整体跳过而被放过；攻击者用极深嵌套和大量分块把解码器拖入长时间运行。

实现位置：模块 `gsb/batch66-go-safety-vuln-03`，文件 `cbor_indefinite_guard.go`，包名 `task`，核心类型 `CborIndefiniteGuard`。对外接口保持不变：NewCborIndefiniteGuard(cfg CborGuardConfig) *CborIndefiniteGuard；Config() CborGuardConfig；Decode(data []byte) (CborValue, error)；Validate(data []byte) (DecodeReport, error)；Chunks(data []byte) (int, error)；TagPath(data []byte) ([]uint64, error)；IsAllowedTag(tag uint64) bool；Stats() CborGuardStats；Reset()；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 输入只允许恰好一个数据项，剩余字节返回 ErrTrailingBytes；长度或分块不足返回 ErrTruncated；输入为空返回 ErrInvalidArgument。
转换与判定：
② 不定长字节串与文本串由若干定长分块拼接，遇到断点结束；分块主类型必须与容器一致，否则返回 ErrMisplacedBreak；拼接结果放在同一个值里并标记为不定长。
③ 不定长数组与映射读到断点结束；映射键值必须成对出现，键位置读到断点表示映射结束，值位置读到断点返回 ErrMisplacedBreak。
④ 断点只能关闭不定长容器：出现在顶层、定长数组或定长映射内部一律返回 ErrMisplacedBreak，不尝试重新同步到下一个字节。
⑤ 容器栈必须后进先出，断点只关闭最近打开的不定长容器；嵌套层级超过上限返回 ErrDepthLimit，失败时不返回部分对象。
⑥ 映射的键必须是定长标量，只允许无符号整数、负整数、定长字节串与定长文本串；不定长字符串、数组、映射或带标号的键返回 ErrInvalidMapKey。
⑦ 映射键按语义值比较，重复键返回 ErrDuplicateKey；一个键为不定长字符串时的比较方式以拼接后的内容为准。
⑧ 类型标号只允许登记集合内的数值，未登记返回 ErrUnknownTag，即使负载可以被完整跳过；同一主项上的多个标号按从外到内的顺序记录。
⑨ 不定长文本串的每个分块必须各自是合法文本，拼接后再校验一次；任一位置失败返回 ErrInvalidArgument。
⑩ 嵌套深度、分块总数与字符串净荷总字节分别受上限约束，超过分别返回 ErrDepthLimit、ErrChunkBudget 与 ErrByteBudget；净荷字节按拼接后的长度累计。
终态、快照与统计：
⑪ 解码成功返回完整值对象，同时累计解码次数、失败次数、断点数、带标号值数、分块数与观察到的最大深度；校验、分块计数与标号路径接口使用同一套规则，任一失败都不产生报告。
⑫ 快照保留统计计数与登记集合，恢复后计数延续；Reset 清零统计但保留登记集合；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，失败时统计不变。

验收口径：给出断点落在定长容器内时的失败结论、未登记标号的拒绝结果，以及分块与字节预算耗尽时的计数。

硬约束：
- 并发/原子：任何一步失败整体拒绝，不返回部分对象。
- 快照/恢复：快照保留统计计数与登记集合，恢复后计数延续且往返逐项一致。
- 确定性/顺序：断点只关闭不定长容器，容器栈后进先出；同一输入重复解码得到相同结构与统计增量。
- 上限/预算：嵌套深度、分块数与解码字节分别封顶。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
