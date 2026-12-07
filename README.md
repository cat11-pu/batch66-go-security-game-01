# batch66-go-safety-auth-03

模块路径：`gsb/batch66-go-safety-auth-03`
包名：`task`
实现文件：`radius_eap_fragment_binding.go`
用例目录：`tests/`

## 题面

同一认证轮次的 EAP 分段必须始终按报文出现顺序拼装，状态属性逐字绑定该轮次，消息认证器覆盖含状态属性与全部分段的完整报文；分段缺失、顺序颠倒、跨轮次混入或认证器只覆盖首段都丢弃整包，累计长度超限时整包拒绝且不留可复用残留。

失败边界：接入服务收到的同一认证请求里，多个 EAP 分段被按长度重新排序，拼出的报文与对端发送的顺序不同；另一个请求回传了上一轮的状态属性，却夹带了本轮的新分段，仍然被当作同一轮处理；还有请求的消息认证器只覆盖首段，后续追加的分段没有进入校验。累计长度超过上限时，部分分段已经被缓存，整包丢弃后下一包又拼接了残留内容。

实现位置：模块 `gsb/batch66-go-safety-auth-03`，文件 `radius_eap_fragment_binding.go`，包名 `task`，核心类型 `RadiusEapFragmentBinding`。对外接口保持不变：NewRadiusEapFragmentBinding(cfg RadiusConfig) *RadiusEapFragmentBinding；Config() RadiusConfig；SetNow(now time.Time)；RegisterClient(clientID string, secret []byte) error；OpenRound(clientID string) (EapRound, error)；Round(roundID string) (EapRound, bool)；AuthenticatorFor(req RadiusRequest) ([]byte, error)；Submit(req RadiusRequest) (AssembledMessage, error)；CloseRound(roundID string) error；Stats() RadiusStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 调用方标识与共享密钥都必须非空，重复登记返回 ErrClientExists；未登记调用方不能开启轮次，返回 ErrClientNotFound。
② OpenRound 为每个轮次生成新的轮次标识与状态属性，状态属性必须非空且不同轮次不同；处于开放状态的轮次数量受 MaxOpenRounds 限制，超出返回 ErrRoundBudget。
转换与判定：
③ 一个请求必须携带恰好一个状态属性；缺失、重复或与当前轮次不逐字一致都返回 ErrRoundMismatch，按跨轮次丢弃整包。
④ EAP-Message 分段必须按报文出现顺序拼装，不得按长度或内容重排；首个分段必须包含完整的 EAP 头，头长小于四或声明长度与分段总长不符分别返回 ErrBadEAPHeader 与 ErrFragmentGap。
⑤ 单次请求的分段数量受 MaxFragments 限制，超出返回 ErrTooManyFragments；拼装后的总长度受 MaxMessageBytes 限制，超出返回 ErrMessageTooLarge。
⑥ 消息认证器必须覆盖状态属性与全部分段；认证器长度不符或内容不符返回 ErrBadAuthenticator，整包丢弃且轮次保持可再次提交。
⑦ 认证器通过后才交付报文；一个轮次只交付一次，重复提交返回 ErrRoundComplete；CloseRound 幂等，关闭后的轮次提交返回 ErrRoundClosed，未知轮次返回 ErrRoundNotFound。
⑧ 累计长度超过上限时先整包拒绝，不得把已读分段留在轮次里供下一包复用。
⑨ 同一请求出现两个状态属性时整包拒绝，不得取其中一个继续拼装。
⑩ 认证器只覆盖首段、后续分段再追加时判定为不符，整包丢弃，不得把追加分段补进已认证报文。
终态、快照与统计：
⑪ 快照保留调用方密钥、轮次状态属性、轮次状态与交付计数；恢复后的开放轮次仍可提交，已交付轮次仍不得重复交付。
⑫ Restore 不接受空载荷或无法识别的载荷，返回 ErrBadSnapshot 且现有轮次、状态属性与计数不变。

验收口径：需交回分段顺序颠倒与状态属性串轮时的丢弃计数、认证器不符后再次提交的结果，以及快照恢复后已交付轮次的重复提交结论。

硬约束：
- 并发/原子：同一轮次的并发提交只能有一个交付成功，其余必须是已完成或丢弃。
- 快照/恢复：状态属性逐字绑定并随快照往返，跨轮次不得复活；恢复后开放轮次仍可提交，已交付轮次仍不得重复交付。
- 顺序/完整：分段按出现顺序拼装，认证器覆盖全部分段且拼装后不得改写。
- 上限/预算：开放轮次数量与单报文长度受 MaxOpenRounds、MaxFragments、MaxMessageBytes 约束。

## 运行方式

```bash
go test ./...
```
