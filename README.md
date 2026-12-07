# batch66-go-game-av-07

模块路径：`gsb/batch66-go-game-av-07`
包名：`task`
实现文件：`bilateral_skin_smoother.go`
用例目录：`tests/`

## 题面

肤色双边平滑器必须在固定窗口内按空间距离与颜色差共同加权，平滑只在肤色掩码内生效、掩码边界取零权重；每帧访问像素数受预算约束，未访问像素保留上一帧结果并标记未更新。

失败边界：竖屏直播的虚拟形象合成链路在近景镜头下出现两类互相矛盾的投诉：一类是鼻翼与颧骨附近的高光噪点仍然跳动，另一类是五官轮廓被抹平，嘴缝和眉线糊成一片。负责磨皮的模块把窗口内所有邻居一视同仁地平均，颜色反差很大的边缘也被混进来；为压住耗时，它在单帧里处理到一半就停下，未处理的像素被直接写成零，下一帧又从头开始，画面出现方块状的跳变。肤色掩码已经算好，模块却只把它当作开关，没有在窗口内排除掩码之外的样本。

实现位置：模块 `gsb/batch66-go-game-av-07`，文件 `bilateral_skin_smoother.go`，包名 `task`，核心类型 `BilateralSkinSmoother`。对外接口保持不变：NewBilateralSkinSmoother(cfg SmoothConfig) *BilateralSkinSmoother；Config() SmoothConfig；SetKernel(radius int, table [256]float64) error；KernelGeneration() int；Submit(frame PixelFrame) error；Process(limit int) (int, error)；Done() bool；Result() (SmoothResult, error)；Pixel(x, y int) (byte, bool)；Updated(x, y int) bool；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() SmoothStats；Reset() error。

落地规则：
初始与登记：
① 帧的宽高必须为正，像素与掩码长度都等于宽乘高，掩码只接受 0 和 1，否则 Submit 返回 ErrInvalidFrame。
② 窗口半径只接受 0 到 8；越界时 SetKernel 与 Submit 都返回 ErrKernelRange，且当前核参数与代次保持不变。
③ SetKernel 成功后核参数代次加一；代次随快照往返，恢复后再次换核从上一代继续递增，不回到零。
转换与判定：
④ 像素按行优先顺序推进，Process 返回本次实际访问的像素数；limit 非正时使用本帧剩余预算。
⑤ 掩码为 0 的像素不被滤波，结果保持输入值，但仍算作已访问并计入处理量。
⑥ 掩码为 1 的像素用窗口内同时属于掩码的邻居加权平均，空间权重随距离衰减，颜色权重取自颜色差表；像素与邻居颜色差为零时颜色权重取一。
⑦ 掩码边界按零权重处理，窗口不把掩码之外的颜色带进结果；强边缘两侧不被混合。
⑧ 单帧访问像素数受 MaxPixels 硬上限约束；预算用尽后 Done 为真，未访问像素保留上一帧结果并标记未更新，再次推进返回 ErrFrameBudget。
⑨ 提交新帧时，未访问像素沿用上一帧同几何结果；没有上一帧时沿用本帧输入值，所有更新标记清零。
终态、快照与统计：
⑩ 快照保留处理游标、上一帧结果缓冲、更新标记、核参数代次与累计统计；恢复后从下一个像素继续，不重复访问已处理像素。
⑪ Restore 只接受本模块写出的快照；空载荷或无法识别的载荷返回 ErrBadSnapshot，当前帧、游标与统计保持不变。
⑫ Result 与 Pixel 只对已提交的帧可用，没有帧时返回 ErrNoFrame 或 false；Reset 丢弃当前帧与统计但保留核参数。

验收口径：验收需给出平坦肤色区域、单个高光噪点与肤色和深色背景强边缘三处的像素结论，以及预算用尽时的已访问像素计数与未更新像素数。

硬约束：
- 确定性/顺序：同一帧、同一掩码与同一组核参数必须得到逐像素相同的结果，恢复后继续处理也不得改变已访问像素。
- 上限/预算：单帧像素数与窗口半径各有硬上限，预算用尽必须失败关闭而不是写出半个结果。
- 快照/恢复：处理游标、上一帧结果缓冲与核参数代次必须随快照往返，恢复后从下一个像素继续。

## 运行方式

```bash
go test ./...
```
