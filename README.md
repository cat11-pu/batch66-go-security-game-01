# batch66-go-game-av-06

模块路径：`gsb/batch66-go-game-av-06`
包名：`task`
实现文件：`frame_orientation_applier.go`
用例目录：`tests/`

## 题面

方向落地器必须把容器声明的旋转角与水平镜像真正落到像素上，同一组角度与镜像标志只对应一种目标几何与一种像素排布；重排完成后方向描述即被清零，任何时刻都不留下半个目标帧。

失败边界：横版游戏的回放录制链路在导出竖屏片段时出现方向错乱：同一段录像在部分设备上被顺时针转了九十度，另一些设备又整体倒置一百八十度；转码服务把旋转角度写进帧描述却没有搬动像素，播放端读到角度后又转了一次，画面来回摆动。宽高交换之后步幅仍沿用旧值，两个色度平面没有跟着新的几何走，方向标记在重排之后也没有清零，同一段素材经过不同处理顺序还会得到不同的像素排布。

实现位置：模块 `gsb/batch66-go-game-av-06`，文件 `frame_orientation_applier.go`，包名 `task`，核心类型 `FrameOrientationApplier`。对外接口保持不变：NewFrameOrientationApplier(cfg OrientationConfig) *FrameOrientationApplier；Config() OrientationConfig；TargetSize(width, height, rotation int) (int, int, error)；Validate(frame *Frame) error；SetRotation(frame *Frame, rotation int) error；SetMirror(frame *Frame, mirror bool) error；ClearMetadata(frame *Frame) error；Apply(frame *Frame) (*Frame, error)；Begin(frame *Frame) error；Step(rows int) (int, error)；Progress() (done, total int, active bool)；Finish() (*Frame, error)；Abort() error；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() OrientationStats。

落地规则：
初始与登记：
① 旋转角只接受 0、90、180、270 四个值；其他角度返回 ErrBadRotation，宽或高非正返回 ErrInvalidFrame。
② 90 度与 270 度交换目标宽高，180 度与 0 度保持宽高；目标平面的步幅按目标宽度计算，不沿用源步幅。
③ 帧的每个平面都必须满足步幅不小于宽度、像素长度覆盖步幅乘高度，否则 Validate 返回 ErrInvalidFrame。
转换与判定：
④ 重排按源像素到目标像素的唯一映射完成：90 度把源左上角送到目标右上角，180 度同时反转行列，270 度把源左上角送到目标左下角。
⑤ 水平镜像在旋转之后统一应用，只翻转目标列号；同一组角度与镜像标志只能产生一种结果。
⑥ 两个色度平面跟随亮度平面做同样的映射；目标色度宽高按目标亮度宽高向下取偶，最后一列色度样本按复制补齐。
⑦ 重排得到的帧把旋转角置零、镜像标志置否，且只置零一次；调用方传入的源帧描述保持原值。
⑧ 目标亮度像素数超过 MaxPixels 时返回 ErrFrameBudget，源帧像素、角度与镜像都不变，拒绝计数加一，也不留下半个目标帧。
⑨ Begin 之后用 Step 按源行推进并返回本次实际移动的行数；未全部完成时 Finish 返回 ErrJobIncomplete，Abort 之后 Step 与 Finish 都返回 ErrNoActiveJob。
⑩ 同一帧已经处于推进中时再次 Begin 返回 ErrJobInUse；Step 的入参非正时按剩余全部行处理。
终态、快照与统计：
⑪ 快照保留已完成行号、源与目标的步幅以及方向标志；恢复后从下一行继续，不重复清零方向描述，完成时恢复计数加一。
⑫ Restore 只接受本模块写出的快照；空载荷或无法识别的载荷返回 ErrBadSnapshot，当前任务与统计保持不变。

验收口径：验收需给出 3×2 帧在 90 度与 270 度下的目标尺寸、镜像后的首行像素，以及一次中途快照恢复后的完成行数与统计。

硬约束：
- 确定性/顺序：同一帧、同一角度与同一镜像标志必须产生逐像素相同的目标帧，并发重排只能得到同一种结果。
- 上限/预算：目标亮度像素数受 MaxPixels 硬上限约束，超限必须失败关闭且不留下半个目标帧。
- 快照/恢复：已完成行号、源目标步幅与方向标志必须随快照往返，恢复后从下一行继续而不是从头再来。

## 运行方式

```bash
go test ./...
```
