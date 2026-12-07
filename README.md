# batch66-go-safety-net-01

模块路径：`gsb/batch66-go-safety-net-01`
包名：`task`
实现文件：`bgpsec_path_validation.go`
用例目录：`tests/`

## 题面

安全路径的段序、前段摘要链与签名者必须始终整体自洽：每段摘要只能由上一段摘要与段内声明的自治系统号决定，签名只能由该段声明的自治系统密钥生成；段序错乱、缺段、重复自治系统、签名者不符、签名到期或段数超限都必须使整条路径无效，不得留下部分有效或可复用的结论。

失败边界：一条经由多个自治系统转发的安全路径，在验签侧被整条判为无效，可逐段单独查看时每一段的摘要与签名都能对上；把段按原顺序重新拼接后，结论又时好时坏。根因是路径被拆成逐自治系统的段之后，段序、前段摘要与签名者三者没有一起核验，任何一处错位都可能被当成有效路径放行。

实现位置：模块 `gsb/batch66-go-safety-net-01`，文件 `bgpsec_path_validation.go`，包名 `task`，核心类型 BgpsecPathValidation。对外接口保持不变：NewBgpsecPathValidation(cfg BgpsecConfig) *BgpsecPathValidation；Config() BgpsecConfig；SetNow(now int64)；AnchorDigest() string；RegisterKey(asn uint32, key string) error；RemoveKey(asn uint32) error；BuildSegment(asn uint32, index int, prevDigest string, expiresAt int64) (PathSegment, error)；BuildPath(asns []uint32, expiresAt int64) ([]PathSegment, error)；SegmentDigest(seg PathSegment) string；ValidateShape(segments []PathSegment) error；VerifyPath(segments []PathSegment) (PathVerdict, error)；Stats() BgpsecStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 密钥登记要求自治系统号有对应密钥，密钥为空返回 ErrInvalidRequest，重复登记返回 ErrKeyExists，删除未登记密钥返回 ErrKeyNotFound。
② 段序号必须从 1 开始；构建段时前段摘要不能为空，首段必须衔接到登记邻居的锚点摘要，段签名由该段声明的自治系统密钥生成。
③ BuildPath 按给定自治系统顺序生成连续段，段数超过 MaxSegments 时返回 ErrSegmentBudget 且不产出任何段；空列表返回 ErrInvalidRequest。
转换与判定：
④ 验签先核对段数、段序连续、算法一致与签名者，再逐段重算摘要，最后核验签名；任一环节失败整条路径无效。
⑤ 签名者必须是该段声明的自治系统，否则返回 ErrSignerMismatch；签名者密钥未登记返回 ErrKeyNotFound。
⑥ 段内自治系统号或前段摘要被改动后重算的摘要与段内摘要不一致，返回 ErrDigestMismatch；签名被改动返回 ErrBadSignature。
⑦ 段序颠倒、索引不连续或缺少中间段都返回 ErrSegmentOrder，不允许按索引重排后继续验签。
⑧ 同一自治系统在一条路径里出现两次时整条路径判为无效，不得按重复段继续验签。
⑨ 每段带有到期时刻；逻辑时钟超过到期时刻后再次验签必须判为 ErrExpired，即使该路径此前验签通过并被复用，也不得沿用旧结论。
⑩ 首段缺少邻居签名或首段前摘要不是锚点摘要时，整条路径无效，不存在部分有效的路径。
⑪ 并发验签与密钥登记必须得到一致结果，统计按每次验签累加：有效路径计入 PathsValid，失败计入 PathsRejected，已检查段数计入 SegmentsChecked。
终态、快照与统计：
⑫ 快照保留密钥、逻辑时钟与全部计数；恢复后旧密钥仍可用于验签、计数延续；空载荷或无法识别的载荷返回 ErrBadSnapshot，现有状态保持不变。

验收口径：验收时需给出段序打乱与缺段两种输入下的拒绝理由、摘要链断开时的定位结果，以及快照恢复后旧密钥的验签结论。

硬约束：
- 并发/原子：并发验签与登记必须串行化到一致状态，计数不丢不重。
- 快照/恢复：密钥与计数必须随快照往返。
- 确定性/顺序：段序与摘要链必须逐段衔接，任何缺段或错序都整条失败。
- 上限/预算：段数受 MaxSegments 约束，超限失败关闭且不产出部分结果。

## 运行方式

```bash
go test ./...
```
