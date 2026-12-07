# batch66-go-game-av-03

模块路径：`gsb/batch66-go-game-av-03`
包名：`task`
实现文件：`intra_mode_selector.go`
用例目录：`tests/`

## 题面

每个块的预测模式只由邻块可用性、方向外推残差与模式编号惩罚决定，候选集必须随可用邻块收缩；同一帧与同一遮罩必须产生逐块相同的模式与代价。

失败边界：画面里的大面积条纹区域出现成片方块状残差，平坦区域的代价反而高于纹理区域。遮罩边缘的块引用了不存在的像素，重建后出现亮边。同一帧重复决策得到的模式不一致。

实现位置：模块 `gsb/batch66-go-game-av-03`，文件 `intra_mode_selector.go`，包名 `task`，核心类型 `IntraModeSelector`。对外接口保持不变：NewIntraModeSelector(cfg IntraSelectorConfig) *IntraModeSelector；Config() IntraSelectorConfig；LoadFrame(pixels []int, width, height int, coded []bool) error；BlockGrid() (cols, rows int)；AvailableModes(blockX, blockY int) []IntraMode；NextBlock() (BlockDecision, error)；RunFrame() (FrameReport, error)；Decision(blockX, blockY int) (BlockDecision, bool)；Decisions() []BlockDecision；Stats() SelectorStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 帧宽高必须为正且能被块尺寸整除，像素数必须等于宽乘高；coded 为空表示全部参与，否则长度必须等于块数；非法装载返回 ErrInvalidRequest，未装载时取块返回 ErrNoFrame。
转换与判定：
② 块按行优先遍历，未参与决策的块直接跳过且不产生决定；遍历结束后 NextBlock 返回 ErrFrameComplete，RunFrame 报告完成。
③ 上邻、左邻、左上邻的可用性由 coded 与块坐标共同决定；不可用的邻块其边界像素不得被引用。
④ 候选模式按固定次序排列：都不可用时只有直流；只有上邻时保留垂直与直流；只有左邻时保留水平与直流；上邻、左邻都可用时按右下、左下次序加入两个对角模式，但左上邻不可用时对角模式仍不可选。
⑤ 直流预测取所有可用边界像素的均值并四舍五入，一个邻块都不可用时取 128；垂直预测复制上边界，水平预测复制左边界。
⑥ 右下对角每个位置取上边界同列像素、左边界同行像素与左上角像素三者的均值并四舍五入；左下对角取上边界镜像列像素、左边界镜像行像素与左上角像素三者的均值并四舍五入；边界像素不足时复制最近可用的像素，不使用零值填充。
⑦ 代价等于预测块与原块的绝对差和加上模式编号乘以固定惩罚权重，模式编号按直流、水平、垂直、右下对角、左下对角的次序从零开始；取代价最小者，代价并列时按同一固定次序取先者。
⑧ 每帧最多决策 MaxDecisionsPerFrame 个块；超出预算的块直接使用直流模式，候选数记为一、代价记为零，并标记为预算跳过，已分析的块不受影响。
⑨ 同一帧、同一遮罩必须产生逐块相同的模式与代价；两个独立实例按相同顺序调用必须得到完全相同的决定。
终态、快照与统计：
⑩ 快照必须包含帧像素、遮罩、块游标、已决模式表与统计；恢复后从下一块继续，不得重复决策已完成的块；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
⑪ Stats 返回已装载帧数、参与决策的块数、按预算分析的块数与预算跳过的块数；Config 返回构造时的配置。

验收口径：须给出条纹块与平坦块的模式与代价差异、遮罩缺角处的候选模式个数，以及预算用尽后剩余块的模式与被跳过计数。

硬约束：
- 确定性/顺序：同一帧与同一遮罩下逐块结果必须确定。
- 上限/预算：单帧决策块数与候选模式数各有硬上限，超预算块使用直流模式且不改写已决结果。
- 快照/恢复：块游标、邻块可用性与已决模式表必须随快照往返，恢复后从下一块继续。

## 运行方式

```bash
go test ./...
```
