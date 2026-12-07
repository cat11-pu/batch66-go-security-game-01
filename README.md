# batch66-go-game-render-06

模块路径：`gsb/batch66-go-game-render-06`
包名：`task`
实现文件：`morphological_aa_classifier.go`
用例目录：`tests/`

## 题面

同一亮度图、阈值与配置下，端点、模式、权重与提交像素必须逐像素一致，一个像素最多混合一次。

失败边界：斜边和细线缩放后出现明显硬阶梯，墙体转角多出发灰的边；同一亮度图在不同运行顺序下还会得到不同混合权重。

实现位置：模块 `gsb/batch66-go-game-render-06`，文件 `morphological_aa_classifier.go`，包名 `task`，核心类型 `MorphologicalAaClassifier`。对外接口保持不变：NewMorphologicalAaClassifier(cfg AaConfig) *MorphologicalAaClassifier；Config() AaConfig；BeginFrame(frameID, width, height int) error；SetLuma(luma []float64) error；SetColor(colors []RGB) error；Classify() ([]EdgeSegment, error)；Blend() ([]RGB, error)；Pixel(x, y int) (RGB, bool)；Stats() AaStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

落地规则：
初始与登记：
① BeginFrame 要求帧号非负、宽高为正，否则返回 ErrInvalidFrame；失败保留上一帧的输入、分类与已提交像素，成功清空本帧状态但保留配置。
② SetLuma 与 SetColor 只能在 BeginFrame 之后调用，长度等于宽乘高，亮度与颜色分量必须是有限值且落在零到一；缺帧返回 ErrNoFrame，长度或取值非法分别返回 ErrInvalidLuma 与 ErrInvalidColor。
③ 分类开始后亮度与颜色平面锁定，再写入返回 ErrInputLocked；每次设置要么全部生效，要么完全不改变已有平面。
转换与判定：
④ 水平方向逐行寻找亮度局部极大与极小：像素与左右邻居的亮度差都必须严格大于阈值且方向相反才算端点；端点极性取极大为正、极小为负。
⑤ 相邻端点之间的像素段按两端极性与边界位置分类：两端极性相反为 Z，极性相同为 U，任一端落在画面边界为 L；端点表按行号、再按列号固定顺序生成。
⑥ 段内每个像素按到较近端点距离估算覆盖比例，距离为零的端点像素不参与混合；覆盖比例除以最大混合距离再乘上限系数得到权重，权重钳制到零到一。
⑦ 到较近端点距离超过最大混合距离的像素保持原色；权重为零的像素不写入结果，也不计入混合计数。
⑧ 混合色取两端端点颜色，按像素在段内相对位置线性插值；输出颜色以本帧原色为基，与混合色按权重线性合成；Blend 返回与输入同尺寸、行优先排列的完整颜色平面。
⑨ 水平段全部处理完再处理垂直段；同一像素同时被水平段与垂直段覆盖时只采用水平段的权重，垂直段跳过该像素，保证一个像素最多混合一次。
终态、快照与统计：
⑩ 每帧可分类段数受上限约束，按先行后列、行内从左到右、列内从上到下的次序计数；达到上限后剩余段整段跳过，不计算权重、不改变像素，并计入跳过数。
⑪ 分类幂等：同一帧重复调用返回同一组段与同一权重；Blend 可以重复调用，每次都从原始颜色重新合成，不在上一次结果上叠加。
⑫ Pixel 只返回已混合提交的像素，越界或尚未混合时返回 false；Stats 返回当前帧号、已分类段数、跳过段数、已混合像素数与未混合像素数。

验收口径：须给出斜边的段模式与逐像素权重、全屏纯色输入的段数与混合计数，以及快照恢复前后的聚合像素值。

硬约束：
- 确定性/顺序：同一亮度图、同一阈值与同一配置必须产生逐像素相同的端点、模式与权重。
- 上限/预算：每帧边缘段数有硬上限，超预算段整段跳过，不做部分混合。
- 快照/恢复：快照保留配置、帧号与尺寸、两个平面、端点表、段表、权重表与已提交结果，恢复后 Pixel 与 Stats 与原实例一致，后续混合从恢复状态继续，空载荷或无法识别载荷返回 ErrBadSnapshot 且现有内容不变。

## 运行方式

```bash
go test ./...
```
