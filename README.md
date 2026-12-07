# batch66-go-safety-net-04

模块路径：`gsb/batch66-go-safety-net-04`
包名：`task`
实现文件：`nat_fragment_mapping.go`
用例目录：`tests/`

## 题面

分片映射必须始终满足首片建映射与标识唯一：映射键由源地址、目的地址、协议与标识组成，只有偏移为零的首片才登记内部端点并选取新标识，后续分片只能查找已有映射并按同一键重写地址与标识；缺首片、键冲突、偏移越界或映射到期都丢弃且不占预算。

失败边界：一个内部端点的数据报分成多片后，只有首片完成地址与标识改写，后续分片仍带旧标识到达，接收端把它们当成另一条流丢弃，已建立的会话随之中断；另一些分片在首片尚未到达时就被放进映射表，占用了标识却指不到内部端点。根因是分片键、标识选取、首片建映射与存活期没有放在同一个状态机里。

实现位置：模块 `gsb/batch66-go-safety-net-04`，文件 `nat_fragment_mapping.go`，包名 `task`，核心类型 NatFragmentMapping。对外接口保持不变：NewNatFragmentMapping(cfg FragmentConfig) *NatFragmentMapping；Config() FragmentConfig；SetNow(now int64)；RegisterPublic(ip string) error；Translate(publicIP string, frag Fragment) (RewriteResult, error)；Lookup(key FragmentKey) (Mapping, bool)；Release(key FragmentKey) error；ReleaseEndpoint(internalIP string) int；Sweep() int；Checksum(srcIP, dstIP string, payload []byte) uint16；VerifyChecksum(sum uint16, srcIP, dstIP string, payload []byte) bool；RewriteChecksum(sum uint16, oldIP, newIP string) uint16；Stats() FragmentStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 公网地址必须为非空且合法的 IPv4，非法或空地址返回 ErrInvalidRequest，重复登记返回 ErrPublicExists；未登记的公网地址不得翻译并返回 ErrPublicNotFound。
② 分片键由源地址、目的地址、协议与标识组成；协议只接受 tcp、udp、icmp，非法地址或协议返回 ErrInvalidRequest。
转换与判定：
③ 偏移必须是非负的 8 的整数倍且不超过 MaxOffset，否则返回 ErrBadOffset，且不建立映射。
④ 偏移为零的首片到达时创建映射并登记内部端点；同一键的重复首片复用原映射，不重复占用预算。
⑤ 新标识从 FirstID 开始选取，跳过同一公网地址上活动映射已占用的值；标识在存活期内只能指向一个内部端点，耗尽时返回 ErrIDBudget。
⑥ 活动映射数达到 MaxMappings 且出现新键时返回 ErrMappingBudget，不淘汰已有映射。
⑦ 后续分片按同一键查找映射并重写地址与标识；映射不存在或已到期返回 ErrNoMapping，不得凭后续分片建立映射。
⑧ 首片把到期时刻设为当前逻辑时钟加 MappingTTL，映射的创建时刻为当前逻辑时钟，后续分片不延长存活期；映射记录已翻译的分片数，Fragments 按成功翻译次数累加；到期映射不再可见，也不再占用标识与预算，Sweep 返回回收数量并计入 Released；Release 删除一个映射，未找到返回 ErrMappingNotFound，ReleaseEndpoint 删除某内部端点的全部映射并返回数量，二者都计入 Released。
⑨ 偏移为零且更多分片位未置位的完整数据报按首片处理，占用一个映射并改写标识。
⑩ 内部端点更换外部标识后，旧映射以其到期时刻为准回收，不得提前释放或让旧标识立即复用。
⑪ 地址重写后按首片内容更新传输层校验和，后续分片原样保留校验和；校验和重写与校验必须基于同一套 16 位反码和口径。
终态、快照与统计：
⑫ 并发首片翻译同一键只创建一个映射并返回同一标识；快照保留公网地址、映射、到期时刻与计数，空或损坏快照返回 ErrBadSnapshot 且状态不变。

验收口径：验收时需给首片与后续分片的标识对照、两个端点争用同一标识时的分配结果，以及映射到期后标识与预算的回收数量。

硬约束：
- 并发/原子：并发首片与统计必须原子。
- 快照/恢复：映射与计数必须随快照往返。
- 确定性/顺序：同一外部标识在存活期内只能归属一个内部端点；后续分片不得建立映射。
- 上限/预算：映射数、标识数与分片偏移都受上限约束，超限失败关闭。

## 运行方式

```bash
go test ./...
```
