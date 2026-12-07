# batch66-go-game-render-03

模块路径：`gsb/batch66-go-game-render-03`
包名：`task`
实现文件：`thin_film_iridescence_evaluator.go`
检查目录：`tests/`

## 题面

虹彩反射色只由材质参数、厚度与入射角决定，逐样本可复现；预算耗尽时样本保持上一次颜色并标记为 Stale，旧代次厚度图一律不可读。

失败边界：同一薄膜材质在掠射角度下颜色发灰，把厚度从四百纳米调到八百纳米反射峰也没有向长波移动；每帧评价超过预算后，后半个画面的样本仍用旧颜色却没有标记。厚度图换了新代次后，旧代次的采样仍在被读取，同一像素在两帧之间跳色。

实现位置：模块 `gsb/batch66-go-game-render-03`，文件 `thin_film_iridescence_evaluator.go`，包名 `task`，核心类型 `ThinFilmIridescenceEvaluator`。对外接口保持不变：NewThinFilmIridescenceEvaluator(cfg FilmConfig) *ThinFilmIridescenceEvaluator；Config() FilmConfig；RegisterMaterial(m FilmMaterial) error；Material(id string) (FilmMaterial, bool)；SetThicknessMap(m ThicknessMap) (int, error)；ThicknessAt(u, v float64) (float64, error)；SetBandCount(n int) error；BandCount() int；BandWavelengths() []float64；EvaluateThickness(materialID string, thicknessNm, incidentRad float64) (RGB, error)；PeakWavelength(materialID string, thicknessNm, incidentRad float64) (float64, error)；EvaluateSample(materialID string, index int, incidentRad float64) (FilmSample, error)；ResetBudget() error；Progress() (int, int)；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() FilmStats。

落地规则：
初始与登记：
① 材质标识非空、折射率不小于一、基础反射率在零到一之间、厚度下限为正且上限不小于下限，否则返回 ErrInvalidMaterial；重复标识返回 ErrMaterialExists；未知材质返回 ErrMaterialNotFound。
② 厚度图宽高为正、样本数等于宽乘高，代次必须严格大于当前代次，否则返回 ErrInvalidMap 或 ErrStaleMap；代次相等也按过期处理。
转换与判定：
③ 厚度采样按归一化坐标取最近纹素，坐标超出零到一返回 ErrInvalidSample；样本下标越界也返回 ErrInvalidSample。
④ 波段在三百八十到七百八十纳米之间等间隔，数量限制在三到六十四，改变数量后波长表同步；波长表只由波段数量决定，与材质无关。
⑤ 求值先按材质上下限钳制厚度，再按入射角算膜内折射角与单程光程差，逐波段求相位强度并加权求和；入射角在膜内超过临界条件时退化为基础反射，不计算干涉。
⑥ 厚度为零时干涉项消失，反射色等于基础反射率，不按最小厚度代入。
⑦ 垂直入射仍按膜内光程计算相位，不省略相位差。
⑧ 波段权重两侧对称；波段数为奇数时中间权重取一，两侧按对称权重，不整体放大归一系数。
⑨ 总能量不超过基础反射率与入射能量之积，各通道非负；基础反射率与入射能量都按配置值使用，不随波段缩放；同一参数重复求值结果逐通道相同。
⑩ PeakWavelength 返回干涉最强的波段波长，峰值必须落在可见波段内；厚度增大时峰值向长波方向移动。
⑪ EvaluateSample 消耗一个样本预算；预算用尽返回 ErrBudgetExhausted，样本标记为 Stale 并保持上一次颜色，Progress 只统计成功样本；EvaluateThickness 不消耗样本预算；Stats 分别统计成功样本与 Stale 样本的数量。
终态、快照与统计：
⑫ ResetBudget 清空已评价样本与 Stale 标记；快照保留材质表、厚度图代次与样本游标，恢复后从下一个样本继续，不重复求值；恢复后的材质与波段数必须与快照一致；无法识别的载荷返回 ErrBadSnapshot，且已评价样本保持不变。

验收口径：需要给出四百与八百纳米的峰值波长、掠射前后的通道差、预算耗尽时的 Stale 计数与续跑位置，以及临界条件退化样本的通道值。

硬约束：
- 快照/恢复：材质表、厚度图代次与样本游标随快照往返，恢复后从下一个样本继续。
- 确定性/顺序：同一材质参数、同一厚度图与同一视线必须产生逐样本相同的虹彩反射色。
- 上限/预算：厚度按上下限钳制，单帧样本数有硬上限，超预算样本保持上一次颜色并标记未更新。

## 运行方式

```bash
go test ./...
```
