# batch66-go-safety-auth-20

模块路径：`gsb/batch66-go-safety-auth-20`
包名：`task`
实现文件：`ppp_chap_binding.go`
用例目录：`tests/`

## 题面

点对点链路的网络层可用只取决于本端与对端两个方向都已认证，挑战标识在链路存活期内唯一，摘要必须覆盖标识、随机数与双方名称。

失败边界：点对点链路的双向口令认证出现过单向通过就放行网络层、已消费的挑战被重放后仍被接受、两侧同时发起挑战时挑战标识互相覆盖。

实现位置：模块 `gsb/batch66-go-safety-auth-20`，文件 `ppp_chap_binding.go`，包名 `task`，核心类型 `PppChapBinding`。对外接口保持不变：`NewPppChapBinding(cfg ChapConfig) *PppChapBinding`；`Config() ChapConfig`；`SetNow(now time.Time)`；`OpenLink(linkID, localName, peerName string, secret []byte) error`；`CloseLink(linkID string) error`；`LookupLink(linkID string) (ChapLinkInfo, bool)`；`InitiateChallenge(linkID, from string) (Challenge, error)`；`AcceptChallenge(linkID string, ch Challenge) error`；`LookupChallenge(linkID string, id uint8) (Challenge, bool)`；`Respond(linkID string, challengeID uint8, responder string, response []byte) error`；`PeerAuthenticated(linkID, peer string) bool`；`NetworkReady(linkID string) bool`；`ComputeResponse(challengeID uint8, random []byte, initiator, responder string, secret []byte) ([]byte, error)`；`Stats() ChapStats`；`Snapshot() ([]byte, error)`；`Restore(data []byte) error`。

落地规则：
初始与登记：
① 打开链路要求链路标识、本端名称、对端名称与共享密钥都非空，两端名称不得相同；重复链路标识返回 ErrLinkExists。
② 发起挑战必须指定链路上的本端或对端名称，另一端作为接收方；随机数长度不得低于 MinRandomBytes，非正配置按 16 处理；随机数由链路、发起方与挑战序号确定派生，不依赖外部随机源；随机数不足不得补零。
转换与判定：
③ 关闭未知链路返回 ErrLinkNotFound；已关闭或认证失败的链路上的后续操作返回 ErrLinkClosed。
④ 每条链路的挑战标识只有一字节且在该链路存活期内不得重复；跨链路可以使用相同标识；两侧同时发起挑战时各自按链路内序号记账，不得复用已发出的标识；标识用尽返回 ErrChallengeBudget。
⑤ 接收外部挑战时校验双方名称与链路一致、标识未用过、随机数达到下限；重复标识返回 ErrChallengeDuplicate，形状不符返回 ErrInvalidRequest。
⑥ 每个挑战只能被应答一次；应答方必须是挑战的接收方，摘要必须覆盖标识、随机数、发起方与接收方，任一不符返回 ErrDigestMismatch 或 ErrResponderMismatch。
⑦ 首个有效应答把应答方记为本方向已认证；同一挑战的第二个应答按重放处理并断开链路。
⑧ 只有本端与对端两个方向都已认证，NetworkReady 才为真；任一方向单独成功不得开放网络层。
⑨ 认证失败、未知挑战或重放都必须断开链路：链路标记为失败，NetworkReady 为假，后续操作返回 ErrLinkClosed；挑战登记阶段的形状错误只拒绝本次登记，不改变链路状态。
⑩ 计算应答摘要的公开能力必须对相同输入返回相同字节，对共享密钥变化返回不同字节；任一输入为空返回 ErrInvalidRequest。
终态、快照与统计：
⑪ Stats 报告累计链路数、当前开启数、累计挑战数、已消费数、当前就绪数与失败链路数。
⑫ 快照保留链路、共享密钥、挑战、消费标记、方向认证状态与统计；恢复后已就绪链路仍就绪，已消费挑战不能再用；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时需要给出只完成一个方向时 NetworkReady 的取值、重放已消费挑战后的链路状态，以及两侧同时发起挑战时标识的分配结果。

硬约束：
- 唯一/覆盖/双向：挑战标识在链路存活期内唯一，摘要必须覆盖标识、随机数与双方名称，两个方向都成功才进入网络层。
- 并发/原子：两侧并发发起挑战必须原子分配标识，不得互相覆盖。
- 快照/恢复：挑战、消费标记与方向认证状态必须随快照往返，恢复后不得复活已消费挑战。
- 上限/预算：每条链路的挑战数量受上限约束，达到上限失败关闭。

## 运行方式

```bash
go test ./...
```
