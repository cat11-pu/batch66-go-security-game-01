# batch66-go-game-render-02

模块路径：`gsb/batch66-go-game-render-02`
包名：`task`
实现文件：`rail_camera_path_follower.go`
检查目录：`tests/`

## 题面

相机位姿只由路径弧长与固定前瞻距离决定，恒定线速度下各段按真实弧长等速推进，跨段位置与朝向连续，两端钳制且不环绕。

失败边界：轨道相机沿分段曲线推进时，短段走得飞快、长段几乎不动；跨过段边界位置会跳一下，末端的朝向还被继续外推。回放同一段镜头时，两次推进得到的位姿序列从小数点后几位开始分叉，切镜时横滚还会突然翻转。

实现位置：模块 `gsb/batch66-go-game-render-02`，文件 `rail_camera_path_follower.go`，包名 `task`，核心类型 `RailCameraPathFollower`。对外接口保持不变：NewRailCameraPathFollower(cfg PathFollowerConfig) *RailCameraPathFollower；Config() PathFollowerConfig；BuildPath(pathID string, segments []PathSegment) (PathInfo, error)；CurrentPath() (PathInfo, bool)；SetSpeed(speed float64) error；SetLookAhead(distance float64) error；SetRollGain(gain float64) error；Seek(arc float64) (Pose, error)；Advance(dt float64) (Pose, error)；Pose() (Pose, bool)；Cursor() float64；TotalLength() float64；Reset() error；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() PathStats。

落地规则：
初始与登记：
① 路径标识必须非空且至少一段，标识为空或无段返回 ErrInvalidPath；相邻段上一段终点与下一段起点不一致返回 ErrPathGap；未装载路径时 Seek 与 Advance 返回 ErrNoPath；段内控制点允许重合，但整段长度为零时按跳过处理。
② 每段按 SamplesPerSegment 个区间取点采样弦长（含首尾），累加得到总弧长与每段区间；弧长表按段顺序累计，每段保留在总弧长上的起止值；四个控制点完全重合的零长段不占弧长区间，计入 Skipped；输入段数（含跳过段）计入 Segments，Stats 的采样点为各非零段采样点之和。
转换与判定：
③ Seek 把弧长钳制到零与总长之间，超出不环绕，游标与返回位姿一致，负值与超过总长的值都不改变路径数据。
④ Advance 的位移等于速度乘以时间，单次不超过 MaxStep；超过上限按上限处理，不跳段；时间非正返回 ErrInvalidStep。
⑤ 段定位用弧长表完成，段内位置按该段归一化参数求取，归一化参数由段内采样表反查而不按段数均分；两段长度比为一比二时，同样速度走完的耗时比也是一比二。
⑥ 朝向取游标前方 LookAhead 处的切线；超过总长时按末端处理，不向路径外延伸；切线按弧长差归一，弧长差为零时取末段终点切线。
⑦ 横滚取有符号曲率乘以 RollGain，并钳制到正负 MaxRollDeg；直线段曲率为零，曲率符号由切线与世界上方向的叉积决定。
⑧ 游标恰落在段边界时归后一段，切线取后一段起点切线。
⑨ 路径末端的朝向按最后一段终点切线保持，不做外推。
⑩ RollGain 为零时直线段与弯段的横滚都为零，位置与朝向仍按弧长推进。
⑪ 速度必须为正，LookAhead 与 RollGain 必须非负，否则返回 ErrInvalidParam；非法参数不改变当前速度与前瞻距离。
终态、快照与统计：
⑫ Reset 回到起点并清空推进计数；快照保留弧长表代次、游标与上一帧切线，恢复后不重复消耗推进量；恢复后的路径标识与总长必须与快照一致，代次不同则拒绝；Stats 的 Advances 只统计真正移动了游标的调用，EndHits 统计停在末端未移动的调用；无法识别的载荷返回 ErrBadSnapshot，且游标与路径保持不变。

验收口径：需要给出两段长度比为一比二的耗时比、段边界前后的位置连续值、单帧位移被上限限制后的游标，以及恢复后连续推进十帧的游标。

硬约束：
- 快照/恢复：弧长表代次、游标与上一帧切线随快照往返，恢复后不重复消耗推进量，同一帧内多次 Seek 不得改变推进计数。
- 确定性/帧节奏：同一路径、同一速度与同一推进时间必须产生逐帧相同的位置、朝向与横滚。
- 上限/预算：单帧推进弧长与横滚角各有硬上限，超限按上限处理而不跳段。

## 运行方式

```bash
go test ./...
```
