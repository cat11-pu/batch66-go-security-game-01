# batch66-go-game-render-04

模块路径：`gsb/batch66-go-game-render-04`
包名：`task`
实现文件：`ibl_prefilter_integrator.go`
检查目录：`tests/`

## 题面

预滤波结果只由源立方体、粗糙度表与样本预算决定，逐方向可复现；每级按实际样本数归一而不补零，接缝处按邻面距离权重连续混合。

失败边界：环境立方体预滤波到较粗糙的级后，方向分布和最低一级几乎一样窄，棱附近的接缝还留着暗线；预算不足时结果被补零，整体亮度和实际采样数对不上。同一方向连算两次得到不同颜色，最低一级与最粗一级的样本数也没有拉开。

实现位置：模块 `gsb/batch66-go-game-render-04`，文件 `ibl_prefilter_integrator.go`，包名 `task`，核心类型 `IblPrefilterIntegrator`。对外接口保持不变：NewIblPrefilterIntegrator(cfg PrefilterConfig) *IblPrefilterIntegrator；Config() PrefilterConfig；SetSourceCube(cube SourceCube) (int, error)；PlanRoughness(roughness []float64) ([]RoughnessPlan, error)；Plans() []RoughnessPlan；PlanCount() int；SetRoughness(index int, roughness float64) error；FaceDirection(face, x, y int) (Vec3, error)；Integrate(index int, dir Vec3) (PrefilterSample, error)；IntegrateAll(index int) error；Result(index, face, x, y int) (Vec3, bool)；SamplesUsed(index int) int；Reset() error；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() PrefilterStats。

落地规则：
初始与登记：
① 源立方体必须恰好六面、面索引零到五各出现一次、六面尺寸一致、每面像素数等于尺寸平方，否则返回 ErrInvalidCube；登记成功返回递增代次；未登记源立方体时分级或累积返回 ErrNoSource。
② 分级数量在一到上限之间，粗糙度非递减且都在零到一之间，否则返回 ErrInvalidPlan、ErrInvalidRoughness 或 ErrPlanLimit；未规划的分级返回 ErrPlanNotFound。
转换与判定：
③ 每一级的采样数随粗糙度逐级减少，且不低于一。
④ 每个输出方向按粗糙度对应的 GGX 分布重要性采样半程向量并反射成采样方向，半程向量的分布参数只由该级粗糙度决定，样本序列由固定低差异序列给出，可逐次复现；零长方向返回 ErrInvalidDirection。
⑤ 采样方向落在立方体接缝附近时按相邻面补充采样，并按到面中心的距离加权；正好落在棱上时按固定轴序取第一个面再与邻面混合，不重复计数。
⑥ 采样方向落到水平线以下时贡献为零但仍占用样本编号，不提前结束本级。
⑦ 粗糙度为零的一级只取镜面方向单样本，仍写入该级，不跳过。
⑧ 每一级按实际消耗的样本数归一，不补零；预算未用完时不补足到计划样本数；每级样本数与总级数各有硬上限，每级样本预算按方向计，不跨级挪用。
⑨ 输出通道不超过源立方体在被采样方向上读到的最大通道，且非负；已写方向数等于六面像素数之和；Stats 汇总分级数、已写方向、各级累计样本数与源立方体代次。
⑩ 重复累积同一级的结果逐方向相同；重新登记源立方体使分级计划与旧结果整体失效，旧结果不可再查，重新登记后旧代次的结果查询一律失败。
终态、快照与统计：
⑪ 快照保留源立方体、分级计划、已写方向与样本计数，恢复后从下一个方向继续；恢复后的分级表与源立方体代次必须与快照一致；无法识别的载荷返回 ErrBadSnapshot，且计划与结果保持不变。
⑫ Reset 清空分级与结果但保留源立方体，代次不变；再次规划前旧方向查询一律失败。

验收口径：核对粗糙度零点二与零点九两级的方向样本数与总样本数、预算封顶后的归一结果、换源之后的旧结果失效计数，以及重复累积同一级的方向计数。

硬约束：
- 快照/恢复：分级游标、已写方向与样本计数随快照往返，恢复后从下一个方向继续，重复累积不改变已写方向。
- 确定性/顺序：同一源立方体、同一粗糙度表与同一样本预算必须产生逐方向相同的预滤波结果。
- 上限/预算：每级样本数与总级数各有硬上限，超预算按已有样本归一而不补零。

## 运行方式

```bash
go test ./...
```
