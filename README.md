# batch66-go-safety-net-11

模块路径：`gsb/batch66-go-safety-net-11`
包名：`task`
实现文件：`tcp_urgent_pointer_guard.go`
核心类型：`TcpUrgentPointerGuard`
用例目录：`tests/`

## 题面

紧急指针只在发送序号空间内单调前进，带外槽至多保留一个未读字节；缓冲满时带外字节只留空洞，二者退役互不影响。

失败边界：长连接上，紧急指针在两次更新之间来回跳动：较小的更新把指针拉回旧位置，较大的又推走它，接收端时而收到带外字节、时而收不到。带外槽旧字节未读时新字节到达，两个都能读出，丢弃计数仍为零；指针被推到尚未发送的序号之后，连接反被标记成异常。剔除带外字节后，后续序号跟着错位。

实现位置：模块 `gsb/batch66-go-safety-net-11`，文件 `tcp_urgent_pointer_guard.go`，包名 `task`，核心类型 `TcpUrgentPointerGuard`。对外接口保持不变：NewTcpUrgentPointerGuard(cfg UrgentConfig) *TcpUrgentPointerGuard；Config() UrgentConfig；Open(connID string, iss, irs uint32) error；Close(connID string) error；Send(connID string, seq uint32, length int) error；Ack(connID string, ack uint32) error；SetUrgentPointer(connID string, pointer uint32) (PointerVerdict, error)；UrgentPointer(connID string) (uint32, bool)；SendState(connID string) (SendState, error)；Receive(connID string, seq uint32, data []byte, urgentAt int) (ReceiveVerdict, error)；ReadOutOfBand(connID string) (OutOfBandByte, bool)；Holes(connID string) []HoleMark；BufferedBytes(connID string) (int, error)；Stats(connID string) (ConnStats, error)；Summary() GuardStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① Open 要求连接标识非空，重复返回 ErrConnExists，超过 MaxConnections 返回 ErrConnBudget；连接彼此隔离，发送两个序号都从 iss 开始，接收下一序号等于 irs，指针未设置。
转换与判定：
② Send 只接受等于下一发送序号的起点，长度为正；起点不符返回 ErrSequenceGap，未确认字节超过 MaxOutstanding 返回 ErrSendBudget，拒绝不改序号。
③ Ack 只接受未确认序号与下一发送序号之间的确认号，越出两端返回 ErrBadAck，等于下界视为幂等成功；确认推进到或越过指针时，指针回到未设置。
④ 指针只在发送序号空间内前进：不大于当前值的更新按过期忽略，指针不变，不计推进次数。
⑤ 指针必须严格落在未确认序号与下一发送序号之间；落在已确认区间或越过后者的更新无效，只记原因，不置告警，指针不动；恰好等于下一发送序号时按越界处理。
⑥ Receive 起点必须等于接收下一序号，不符返回 ErrSequenceGap；普通字节按序进入缓冲，下一序号按整段长度前进。
⑦ urgentAt 是段内带外字节下标，负值即无带外字节；该字节进入唯一槽，下一序号仍按整段长度前进，后续序号不受影响；下标超出范围或段长为零返回 ErrInvalidArgument。
⑧ 带外槽最多保留一个未读字节；新字节到达时旧字节被丢弃并计入 OutOfBandDropped，槽内只留最新字节；ReadOutOfBand 取走并清空，重复读取返回 false；读走字节后指针不回到未设置，读槽与指针退役互不影响。
⑨ 已用字节加本段普通字节超过 MaxReceiveBuffer 时整段不入缓冲，下一序号仍按整段前进，并登记覆盖整段的空洞，带外字节同时计入丢弃；接收上限为零且缓冲已满时同样丢弃并只留空洞，不占槽。
终态、快照与统计：
⑩ 参数为空、序号超出范围、连接不存在分别返回 ErrInvalidArgument、ErrSequenceGap、ErrConnNotFound，拒绝路径不留半个状态。
⑪ 审计计数按连接累计：Sent、Acked、PointerAdvances、OutOfBandDropped、OutOfBandRead、Holes；Summary 返回连接数与未读槽数。
⑫ 快照保留收发序号、指针、带外槽、空洞与计数；恢复后指针仍只能前进，已读空槽不得复活；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，原状态不变。

验收口径：验收结论给出指针回退与越界的裁决、带外槽连续写入后的保留内容，以及缓冲耗尽时空洞与丢弃的对应。

硬约束：
- 并发/原子：指针推进、槽替换与计数更新在同一次加锁内完成，不出现指针前进而槽未替换的中间态；并发确认只计一次已确认字节，并发收发不得让两个写入看到同一序号。
- 单调/顺序：指针与序号只增不减，过期更新一律忽略，确认推进与指针退役同序。
- 上限/预算：连接数、未确认字节、接收缓冲与未读带外字节都封顶，超过即失败关闭。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch66-go-safety-net-11"`。
