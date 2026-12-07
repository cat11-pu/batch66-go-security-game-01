# batch66-go-safety-net-14

模块路径：`gsb/batch66-go-safety-net-14`
包名：`task`
实现文件：`h2_connect_tunnel_binder.go`
核心类型：`H2ConnectTunnelBinder`
用例目录：`tests/`

## 题面

隧道一旦建立，权威名称解析的地址集合即被固定，存续期间不再使用新解析结果；上游首帧必须在转发任何字节前匹配登记前缀；窗口耗尽只暂停不丢弃。

失败边界：隧道建立后，同一个权威名称在存续期间被重新解析，后续数据被送到新地址，已建立的隧道一半走旧地址一半走新地址；协议字段拼错时上游仍然被连上；权威字段没写端口也被放行。首帧校验只在数据凑满一个报文头之后才做，短首帧直接把隧道关掉；窗口耗尽时数据被丢弃而不是暂停。

实现位置：模块 `gsb/batch66-go-safety-net-14`，文件 `h2_connect_tunnel_binder.go`，包名 `task`，核心类型 `H2ConnectTunnelBinder`。对外接口保持不变：NewH2ConnectTunnelBinder(cfg TunnelConfig) *H2ConnectTunnelBinder；Config() TunnelConfig；RegisterProtocol(name string, preface []byte) error；ProtocolRegistered(name string) bool；RegisterAuthority(authority string, addresses []string) error；OpenTunnel(streamID uint32, req ConnectRequest) (Tunnel, error)；UpstreamFrame(streamID uint32, data []byte) (FrameVerdict, error)；Write(streamID uint32, data []byte) (WriteResult, error)；GrantWindow(streamID uint32, n int) error；CloseTunnel(streamID uint32) error；Lookup(streamID uint32) (Tunnel, bool)；Binding(authority string) (Binding, bool)；Stats() TunnelStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① RegisterProtocol 要求名称与前缀非空，重复返回 ErrProtocolExists，协议数超过 MaxProtocols 返回 ErrProtocolBudget。
② RegisterAuthority 要求权威字段含显式端口，端口落在一到六五五三五之间，地址集合非空且不超过 MaxAddresses；缺端口返回 ErrAuthorityPort，同一权威再次登记允许并替换解析结果。
转换与判定：
③ OpenTunnel 要求方法为 CONNECT、协议已登记、方案与路径字段缺席；不满足分别返回 ErrMethodNotAllowed、ErrProtocolUnknown、ErrForbiddenField。
④ 流标识非零且未占用，重复返回 ErrTunnelExists；打开隧道数超过 MaxTunnels 返回 ErrTunnelBudget。
⑤ 权威字段无已登记解析结果返回 ErrResolveFailed，且不发起上游连接、不占用隧道名额；权威字段含用户信息段时直接拒绝，不进入解析。
⑥ 建立时把权威名称的地址集合复制到隧道并登记绑定项，地址集合与引用计数在同一临界区完成；同一连接多条隧道使用同一权威时共用一个绑定项。
⑦ 隧道存续期间权威再次登记为不同地址，已建立隧道仍用建立时的地址集合，新地址只影响之后的建立。
⑧ 上游首帧必须匹配该协议登记的前缀；前缀不匹配即关闭隧道并返回 ErrFirstFrameMismatch，在转发任何字节之前完成；首帧不足一个完整前缀且仍是前缀时保持等待，不判不匹配。
⑨ 首帧数据超过前缀长度的部分按窗口转发；窗口为零只暂停，不丢弃也不报错。
⑩ Write 只在转发状态可用，否则返回 ErrNotForwarding；窗口不足时只转发可用部分并返回暂停标记，累计转发字节超过 MaxForwardBytes 返回 ErrForwardBudget。
⑪ GrantWindow 只接受正数，窗口增加后不超过 MaxWindow；关闭释放绑定项，同一流重复关闭只释放一次，重复关闭返回成功；已关闭隧道仍可按关闭状态查询；同一绑定项被多条隧道共用时，关闭一条只减少引用计数。
终态、快照与统计：
⑫ 统计打开与关闭的隧道数、活动绑定数、首帧不匹配数、暂停写入数与累计转发字节；快照保留隧道状态、窗口、地址集合、绑定引用与计数；Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot。

验收口径：验收结论要给出协议字段不在登记集合的拒绝结果、权威名称重新解析后隧道的地址集合，以及窗口耗尽与首帧不匹配两种情形下的转发字节数。

硬约束：
- 并发/原子：解析结果绑定、隧道登记与引用计数在同一临界区完成，不会出现隧道已建立而绑定缺失。
- 幂等：关闭只释放一次引用，重复关闭幂等。
- 上限/预算：隧道数、协议数、地址集合与累计转发字节都封顶，超过即失败关闭。
- 并发/确定性：窗口增减与转发字节数在并发写入下保持精确，不出现超额转发。

## 运行方式

```bash
go test ./...
```

测试从模块外部导入实现包：`import impl "gsb/batch66-go-safety-net-14"`。
