# batch66-go-safety-vuln-04

模块路径：`gsb/batch66-go-safety-vuln-04`
包名：`task`
实现文件：`gob_type_registry_guard.go`
用例目录：`tests/`

## 题面

解码只以登记签名为依据，流内声明须与登记逐项一致、整条流恰好消费完毕，任何环节失败都不交出部分结果。

失败边界：跨服务交换的解码审计出现过三类反常结果：未登记的类型标识仍被接收端按声明还原出值；同一类型标识在流里第二次定义时，后一条记录直接覆盖前一条且没有报错；最后一段记录之后残留字节，解码却把前面的值当作完整结果交出。上游因此无法确认值的签名来源，也无法确认整条流是否读完。

实现位置：模块 `gsb/batch66-go-safety-vuln-04`，文件 `gob_type_registry_guard.go`，包名 `task`，核心类型 `GobTypeRegistryGuard`。数据模型：TypeDecl 含 TypeID、TypeName 与按声明顺序排列的 FieldSpec；FieldSpec 只有 Name 与 Kind，Kind 取值限定为 int、string、bool、bytes；WireNode 携带 TypeID、可选的 Decl、按顺序排列的 FieldValue 以及至多一个嵌套 Child；WireStream 是 WireNode 序列加尾部 Trailer。对外接口保持不变：NewGobTypeRegistryGuard(cfg GuardConfig) *GobTypeRegistryGuard；Config() GuardConfig；RegisterType(decl TypeDecl) error；LookupType(typeID string) (TypeDecl, bool)；TypeCount() int；DecodeStream(stream WireStream) ([]DecodedValue, error)；DecodeNode(node WireNode) (DecodedValue, error)；Stats() GuardStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① RegisterType 要求 TypeID 与 TypeName 都非空、Fields 至少一项、字段名非空且互不重复、Kind 在 int、string、bool、bytes 之内；任一不满足返回 ErrInvalidDeclaration，登记表保持原样。
② 重复登记同一 TypeID 且签名逐项一致视为成功，不重复占名额；同一 TypeID 对应不同签名返回 ErrTypeConflict。
③ MaxTypes 为正时限制已登记类型数，达到上限后登记新类型返回 ErrRegistryFull 且不写入；非正表示不限制。
转换与判定：
④ DecodeStream 按节点顺序逐个还原；节点携带的 Decl 在字段数量、字段名、Kind 与顺序上必须与登记签名完全一致，否则返回 ErrSignatureMismatch，且不返回任何值。
⑤ 类型标识只允许首次出现时定义：后续节点再次携带 Decl 即返回 ErrDuplicateDefinition；已登记类型在流中首次出现却没有 Decl 时返回 ErrMissingDefinition。
⑥ 流内出现未登记的 TypeID 返回 ErrUnknownType，不还原该值，也不返回已处理的前序值。
⑦ 每个节点的 FieldValue 必须与该类型登记的字段逐一对应，数量、名字、Kind 与顺序都要一致；多字段、少字段或名字错位返回 ErrValueShape。
⑧ 单值负载按该值全部 Text 与 Data 字段的长度之和计算，超过 MaxValueBytes 返回 ErrValueTooLarge；该上限按值单独计算，不累计整条流。
⑨ 嵌套 Child 计入解码深度，根值深度为 1；MaxDepth 为正时超过即返回 ErrDepthExceeded，非正表示不限制。
终态、快照与统计：
⑩ 解码成功的判定条件是最后一个节点之后 Trailer 为空；Trailer 非空返回 ErrTrailingBytes，已经还原的值全部作废；DecodeNode 每次按一条新的单值流处理。
⑪ 任何失败都必须整条流失败：返回的切片为 nil，Stats 的 DecodedValues 不增加，RejectedStreams 只增加一次；成功时按节点顺序返回全部值并逐个累加计数，RegisteredTypes 始终等于当前登记类型数。
⑫ 接口类型字段即便取值为空也不在支持范围内，登记时返回 ErrInterfaceType；签名比较只覆盖登记表里的字段，未导出字段不参与；同一个 TypeName 只能归属一个 TypeID。Snapshot 保留已登记类型与累计统计，Restore 对空载荷或无法识别的载荷返回 ErrBadSnapshot，且现有登记不变。

验收口径：需要给出未登记类型与重复定义的拒绝计数、单值负载与深度的边界结论，以及一次失败解码后登记表与统计的变化。

硬约束：
- 并发/原子：流未完整消费前不交出任何值，失败不留下部分结果。
- 确定性/顺序：类型标识只允许首次出现时定义，重复定义一律拒绝。
- 上限/预算：登记类型数、解码深度与单值负载都有上限，超限失败关闭。

## 运行方式

```bash
go test ./...
```
