# batch66-go-game-render-10

模块路径：`gsb/batch66-go-game-render-10`
包名：`task`
实现文件：`weighted_blend_oit_accumulator.go`
用例目录：`tests/`

## 题面

同一片元集合无论提交次序如何，合成色必须相同，权重只依赖深度与透明度；整帧要么提交到新缓冲，要么完整保留上一帧。

失败边界：透明叶片叠在一起时，合成颜色随提交顺序变化，同一组片元正序与反序得到不同结果；近距离片元的边缘发虚，远处片元几乎消失；帧末归一化时偶发除零，整块画面变成背景色。

实现位置：模块 `gsb/batch66-go-game-render-10`，文件 `weighted_blend_oit_accumulator.go`，包名 `task`，核心类型 `WeightedBlendOitAccumulator`。对外接口保持不变：NewWeightedBlendOitAccumulator(cfg BlendConfig) *WeightedBlendOitAccumulator；Config() BlendConfig；BeginFrame(frameID, width, height int, background []Color) error；Submit(fragments []Fragment) error；Accumulate() (int, error)；Resolve() (BlendFrame, error)；Pixel(x, y int) (Color, bool)；Current() (BlendFrame, bool)；Pending() int；Stats() BlendStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① BeginFrame 要求帧号非负、宽高为正，背景长度等于宽乘高且各通道有限并落在零到一，否则返回 ErrInvalidFrame 或 ErrInvalidBackground。
② 配置要求单帧片元预算与单像素片元预算为正、深度权重下限在零到一、深度缩放非负，否则返回 ErrInvalidConfig。
③ Submit 必须在 BeginFrame 之后，片元坐标落在画面内、深度有限且非负、透明度与颜色分量有限并落在零到一，否则返回 ErrInvalidFragment；一次提交要么全部登记，要么一个都不登记。
④ BeginFrame 清空工作缓冲与待处理片元，但保留已提交帧；在 Resolve 之前 Current 与 Pixel 仍返回上一帧。
转换与判定：
⑤ 片元权重等于透明度乘以深度项；深度项随深度增大而减小，并以深度权重下限封底，不允许把远片元直接丢弃。
⑥ 颜色乘权重累加到颜色缓冲，权重累加到覆盖缓冲；每个像素分别记录接收片元数。
⑦ 累加前按深度升序、再按坐标与颜色分量排序，使同一片元集合与提交顺序无关。
⑧ 单帧接受片元数达到预算后，剩余按同一排序顺序丢弃；单像素接收片元数达到预算后，该像素剩余片元丢弃；丢弃计入统计，不改变已累加值。
⑨ Resolve 把颜色缓冲除以覆盖和得到归一化颜色；覆盖和为零时输出背景色，不做除法。
⑩ 覆盖和作为不透明度与背景合成；覆盖和超过一时按一截断，不把背景反向混回。
终态、快照与统计：
⑪ Resolve 必须整帧原子提交：先在工作缓冲上完成全部像素，再一次性替换已提交帧；任何错误保留上一帧，不暴露半累加画面。
⑫ Pending 返回尚未累加的片元数；Stats 返回帧数、已提交片元数、已接受片元数、丢弃片元数与触及像素数；快照保留配置、帧号与尺寸、背景、颜色缓冲、覆盖缓冲、像素计数、待处理片元、已提交帧与统计；恢复后 Pending、Current 与 Stats 与原实例一致，后续 Resolve 从恢复状态继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时须给出两个不同深度片元正序与反序的合成色、单个半透明片元与背景各半的通道值，以及单帧预算耗尽后的丢弃计数。

硬约束：
- 确定性/顺序：同一片元集合无论提交次序如何都必须得到相同的合成色，权重只依赖深度与透明度。
- 上限/预算：单帧透明片元数与单像素接收片元数各有硬上限，超预算片元丢弃且不改变已累加值。
- 并发/原子：一帧的累加要么整体提交到新缓冲，要么完整保留上一帧，不读取半累加缓冲。
- 快照/恢复：快照必须保留工作缓冲与已提交帧，恢复后不重新累加已接受的片元。

## 运行方式

```bash
go test ./...
```
