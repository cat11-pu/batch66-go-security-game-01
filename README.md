# batch66-go-game-dev-14

模块路径：`gsb/batch66-go-game-dev-14`
包名：`task`
实现文件：`room_join_code_warden.go`
用例目录：`tests/`

## 题面

加入码只在所属房间代际与有效帧内可用，尝试预算耗尽即作废；同一加入请求编号只占一个席位，重签只让旧代际失效而不释放已占席位。

失败边界：房间加入码上线后出现了几种异常：同一个加入请求被重复提交，房主看到两个席位被同一名玩家占用；错误码连续输错后，正确码仍然能进房，尝试预算没有作废；房主重签加入码后，旧码还能进房，而已进房成员的席位又被重新分配。

实现位置：模块 gsb/batch66-go-game-dev-14，文件 room_join_code_warden.go，包名 task，核心类型 RoomJoinCodeWarden。对外接口保持不变：NewRoomJoinCodeWarden(cfg WardenConfig) *RoomJoinCodeWarden；Config() WardenConfig；OpenRoom(roomID string, seats int) (RoomInfo, error)；Room(roomID string) (RoomInfo, bool)；Resign(roomID string) (int, error)；IssueCode(roomID string, frame int) (JoinCode, error)；Join(req JoinRequest) (JoinResult, error)；LookupCode(code string) (JoinCode, bool)；LookupJoin(requestID string) (JoinResult, bool)；Stats() WardenStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求：CodeTTLFrames、AttemptBudget 与 MaxActiveCodes 都为正，否则开房返回 ErrInvalidConfig。房间标识非空、席位数正，否则返回 ErrInvalidRequest；重复开房返回 ErrRoomExists。
② 加入码要求房间存在且签发帧不小于零，否则返回 ErrRoomNotFound 或 ErrInvalidRequest；码在签发帧加 CodeTTLFrames 之前可用，超过该帧返回 ErrCodeExpired。
③ 同时有效的加入码数受 MaxActiveCodes 约束；达到上限再签发返回 ErrCodeBudget，不挤掉旧码。
转换与判定：
④ 错误尝试扣减房间当前有效码的尝试预算；预算耗尽时该码转为已作废并返回 ErrCodeExhausted，之后即使输入正确码也被拒绝。
⑤ 错误尝试尚未耗尽预算时返回 ErrBadCode；正确码但房间已满返回 ErrRoomFull，且不消耗尝试预算。
⑥ 正确码且房间未满时占用编号最小的空席位，返回请求编号、房间、成员、席位、房间代际与帧；同一房间内席位不得重复。
⑦ 同一加入请求编号只占一个席位；重复提交返回首次占位结果，不重复占席、不重复扣减尝试预算。
⑧ 房主重签把房间代际加一，旧代际的全部加入码转为已失效，旧码进房返回 ErrCodeRetired；已进房成员占用的席位不因重签而释放。
⑨ 重签后必须签发新代际的加入码才能进房；新码只对当前代际有效，签发帧使用重签之后的帧。
终态、快照与统计：
⑩ LookupCode 返回加入码当前状态、剩余尝试与有效期；LookupJoin 只返回已成功占位的请求，未知请求返回 false。
⑪ Stats 返回房间数、已占席位数、成功加入数、错误尝试数、作废码数、失效码数、签发码数与拒绝数。
⑫ 快照必须保留房间、代际、加入码、剩余尝试、席位占用与已成功请求；恢复后旧码、剩余尝试与占位结果保持一致；空载荷或非法载荷返回 ErrBadSnapshot 且状态不变。

验收口径：验收时交回错误尝试耗尽前后的码状态、重签前后旧码与新码的进房结果，以及同一请求编号重复提交后的席位占用数。

硬约束：
- 并发/原子：加入码校验、尝试扣减与席位占用在同一步完成，任一条件不满足则房间、码与席位都保持原样。
- 快照/恢复：快照保留房间、代际、加入码、剩余尝试、席位占用与已成功请求，恢复后旧码、剩余尝试与占位结果保持一致，非法载荷返回 ErrBadSnapshot 且状态不变。
- 确定性/顺序：同一请求编号只占一次席位，重签按房间代际递增，错误尝试按提交顺序扣减；席位分配只由当前占用与请求顺序决定，同一输入在任何调用顺序下一致。
- 上限/预算：单码有效帧数、尝试预算与同时有效码数受上限约束，耗尽即失败关闭。

## 运行方式

```bash
go test ./...
```
