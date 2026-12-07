# batch66-go-safety-net-13

模块路径：`gsb/batch66-go-safety-net-13`
包名：`task`
实现文件：`ws_fragment_reassembler.go`
核心类型：`WsFragmentReassembler`
用例目录：`tests/`

## 题面

分片重组只在整条消息收齐后交付，首片携带消息类型、续片必须为延续类型；控制帧可以穿插在分片之间，但自身不得分片；缓冲与分片数任一越限即关闭连接，不交付部分消息。

失败边界：一条文本消息被拆成三片后，第二片之后插入了一个控制帧，重组结果却从第三片重新开始，前半段丢失；控制帧本身也被拆成两片发送，接收端没有报错；二进制消息在末尾追加了任意字节，连接被直接关闭。更常见的是，消息还没收完又来了一个新的首片，前一条消息被静默覆盖；重组缓冲达到上限后，上层仍收到了半条消息。

实现位置：模块 `gsb/batch66-go-safety-net-13`，文件 `ws_fragment_reassembler.go`，包名 `task`，核心类型 `WsFragmentReassembler`。对外接口保持不变：NewWsFragmentReassembler(cfg FragmentConfig) *WsFragmentReassembler；Config() FragmentConfig；Open(connID string) error；Close(connID string) error；Ingest(connID string, frame Frame) (IngestResult, error)；Pending(connID string) (PendingMessage, bool)；Fragments(connID string) int；Buffered(connID string) int；Closed(connID string) bool；Stats(connID string) (ConnStats, error)；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Open 要求连接标识非空，重复返回 ErrConnExists，超过 MaxConnections 返回 ErrConnBudget；每条会话的消息状态彼此隔离。
转换与判定：
② 控制帧包括关闭、心跳与心跳应答，必须 Fin 为真且负载不超过 MaxControlPayload；否则按协议错误关闭连接，分别返回 ErrProtocolViolation 与 ErrControlBudget。
③ 控制帧可以出现在首片与续片之间，不改变未完成消息的类型、缓冲与归属；控制帧自身不计入消息分片数；穿插在首片与首个续片之间时分片计数只算数据帧，控制帧不占名额。
④ 首片携带文本或二进制类型且 Fin 为假，后续片必须是延续类型；延续片在没有未完成消息时返回 ErrProtocolViolation 并关闭。
⑤ 未完成消息期间再收到新的首片判为协议错误，关闭连接且不交付任何部分消息。
⑥ 单帧消息 Fin 为真直接完成；文本消息在完成时校验编码，非法序列关闭连接且不交付，二进制消息不做编码校验，即使负载不是合法文本也不校验。
⑦ 重组缓冲累计超过 MaxMessageBytes 时关闭连接，丢弃已收片段，不交付部分消息并返回 ErrMessageBudget。
⑧ 分片数超过 MaxFragments 时同样关闭并丢弃，返回 ErrFragmentBudget；零长度延续片也按一片计入。
⑨ 完成的消息交付时带上首片的消息类型；完成后缓冲与分片计数清零，连接仍可继续接收新消息。
终态、快照与统计：
⑩ 关闭控制帧关闭连接并丢弃未完成消息；已关闭连接再收到帧返回 ErrConnClosed。
⑪ 关闭是幂等的；关闭后同一标识可以重新打开为新会话，旧消息状态不保留。
⑫ Stats 返回消息数、文本数、二进制数、分片数、控制帧数、协议错误数与丢弃字节；快照保留连接状态、未完成消息与计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot。

验收口径：验收结论要给出控制帧穿插后的重组结果、缓冲与分片上限触发时的连接状态，以及未完成消息收到新首片时的关闭结论。

硬约束：
- 原子：重组完成前不交付任何部分消息，失败即关闭连接。
- 顺序：续片类型必须匹配未完成消息，出现新首片即判错。
- 上限/预算：重组缓冲、控制帧负载与单消息分片数都封顶。
- 确定性：控制帧穿插前后消息归属不变，同一输入在任意穿插位置结论一致。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch66-go-safety-net-13"`。
