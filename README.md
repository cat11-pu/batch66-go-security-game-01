# batch66-go-safety-net-09

模块路径：`gsb/batch66-go-safety-net-09`
包名：`task`
实现文件：`stateless_reset_token.go`
用例目录：`tests/`

## 题面

重置令牌只对登记过的连接标识按标识与当前代数派生；未知短头报文按长度、尾部逐字节比对与迁移窗口裁决，任何不符都静默丢弃，代数推进后旧令牌立即失效。

失败边界：连接迁移期间，端点对未知短头报文回送重置，把仍在验证新路径的连接直接关闭；另一条伪造报文只带随机尾部，也被当作有效重置；还有一条报文长度不足一个令牌，处理逻辑仍向下读取。派生代数推进后，旧令牌仍能通过验证，攻击者可以拿旧令牌反复触发关闭；这套判定是端点最后的防护手段，任何放宽都会让连接提前终止。

实现位置：模块 `gsb/batch66-go-safety-net-09`，文件 `stateless_reset_token.go`，包名 `task`，核心类型 `StatelessResetToken`。对外接口保持不变：NewStatelessResetToken(cfg ResetConfig) *StatelessResetToken；Config() ResetConfig；Register(connID string) error；Generation(connID string) (int, error)；Token(connID string) ([]byte, error)；VerifyToken(connID string, token []byte) (bool, error)；AdvanceGeneration(connID string) (int, error)；BeginMigration(connID string, untilTick int) error；ConfirmPath(connID string, now int) error；HandleShortHeader(packet []byte, now int) (ResetDecision, error)；Stats() ResetStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求 Secret 至少八字节、TokenLen 十六至三十二、ConnIDLen 四至二十，且 MinPacketLen 不小于一加 ConnIDLen 加 TokenLen；不合法时所有操作返回 ErrInvalidConfig。
② 连接标识长度等于 ConnIDLen 且非空；重复登记返回 ErrConnExists；登记后代数从一开始。
转换与判定：
③ Token 只对已登记标识返回，未登记返回 ErrConnNotFound；令牌由 Secret、连接标识与当前代数派生，长度等于 TokenLen，不得返回固定值。
④ 同一标识同一代数取令牌字节一致；标识不同或代数不同得到不同令牌；AdvanceGeneration 把代数加一并立即更换令牌。
⑤ VerifyToken 对未登记标识返回 ErrConnNotFound；长度不等于 TokenLen 或字节不一致返回 false，当前代数的令牌返回 true；代数推进后旧令牌立即返回 false。
⑥ BeginMigration 记录尚未登记的标识与窗口关闭逻辑刻度；标识长度不合法返回 ErrInvalidConnID，刻度不为正返回 ErrInvalidWindow，标识已登记或已在迁移中返回 ErrConnExists。
⑦ ConfirmPath 只在窗口未关闭时把待确认标识登记为连接，代数从一开始；标识不在迁移中返回 ErrNotPending，已到或超过关闭刻度返回 ErrMigrationExpired 且不得登记。
⑧ HandleShortHeader 对长度小于 MinPacketLen 的报文静默丢弃；首字节高位为一时按长头报文忽略；任何情况不得越界读取报文。
⑨ 目标标识已登记时，尾部与当前令牌一致判对端重置并关闭连接；不一致则丢弃，连接保持，不得因伪造报文关闭连接。
⑩ 目标标识在迁移窗口内一律丢弃，不得发送重置；窗口已过仍未确认的标识按未知处理。
⑪ 目标标识未登记且长度足以构造更短重置报文时，尾部不匹配已登记连接当前令牌则返回重置决定，令牌按标识与初始代数派生，重置长度小于触发报文且不小于 MinPacketLen；尾部匹配其他连接令牌时不得发送重置。
终态、快照与统计：
⑫ Stats 返回连接数、待确认数、重置数、关闭数、丢弃数与推进次数；快照保留连接、代数、待确认标识与计数，Restore 拒绝空或无法识别的载荷并返回 ErrBadSnapshot，失败时状态不变；恢复用同一 Secret。

验收口径：验收核对伪造尾部被静默丢弃时的连接计数、迁移窗口内不发送重置的结论，以及代数推进后新旧令牌验证结果。

硬约束：
- 确定性：令牌由标识、代数与密钥确定性派生，同一输入在任意调用顺序下得到相同字节。
- 失败关闭：报文长度不足或尾部令牌不匹配时静默丢弃，不得构造重置。
- 顺序/窗口：迁移窗口内只丢弃不重置，先完成路径验证。
- 快照/恢复：连接数、代数与待确认标识必须随快照往返，恢复后同一标识与代数得到同一令牌。

## 运行方式

```bash
go test ./...
```
