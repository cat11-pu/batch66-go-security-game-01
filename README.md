# batch66-go-game-render-07

模块路径：`gsb/batch66-go-game-render-07`
包名：`task`
实现文件：`early_z_draw_sorter.go`
用例目录：`tests/`

## 题面

本帧不透明绘制项提交次序由深度桶、状态键与编号唯一确定，与提交先后无关，未提交位置保持上一帧次序。

失败边界：远处大物体和近处小物体按提交先后直接写进绘制列表，前沿深度测试提前拒绝比例迟迟不升；同一深度桶两种材质来回交替，状态切换次数比预期翻倍；分帧提交还会冲掉上一帧尾部次序。

实现位置：模块 `gsb/batch66-go-game-render-07`，文件 `early_z_draw_sorter.go`，包名 `task`，核心类型 `EarlyZDrawSorter`。对外接口保持不变：NewEarlyZDrawSorter(cfg SortConfig) *EarlyZDrawSorter；Config() SortConfig；BeginFrame(frameID int) error；Submit(items []DrawItem) error；Sort() ([]DepthBucket, error)；Commit() (DrawList, error)；Current() (DrawList, bool)；Pending() int；Stats() SortStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

落地规则：
初始与登记：
① BeginFrame 要求帧号非负；桶宽、桶数上限与提交预算为正，状态切换预算非负，否则返回 ErrInvalidFrame 或 ErrInvalidConfig；失败保留上一帧结果，成功清空本帧绘制项、桶表与游标，并以上一帧绘制列表作为未提交底稿。
② Submit 只能在 BeginFrame 之后、Sort 之前调用；帧外提交返回 ErrNoFrame，已排序后再提交返回 ErrFrameLocked。
③ 绘制项编号必须为正且同帧内不重复；着色器键与材质键不能为空；最近与最远深度有限、非负且最近不大于最远；取值非法返回 ErrInvalidItem，编号重复返回 ErrDuplicateItem。
④ 一次提交要么全部登记，要么一个都不登记；透明与半透明项登记后不进入不透明排序，仍走原有透明绘制路径，不占桶也不计入提交预算。
转换与判定：
⑤ Sort 要求至少一个绘制项，否则返回 ErrNoItems；未排序调用 Commit 返回 ErrNotSorted。
⑥ 最近深度按包围盒最近可见角点算，除以桶宽向下取整得桶号；桶号小于零按零处理，超过桶数上限的项并入最后一个桶，不再细分。
⑦ 桶内先按状态键分组，状态键由着色器与材质组合，组间按状态键字典序，组内按绘制项编号升序。
⑧ 状态切换预算按桶内新建组计数：每桶第一组不占预算，之后每新建一组消耗一次；预算用尽后该桶剩余项并入最后一组，组内仍按编号升序；报表切换数只统计已执行切换。
⑨ 排序结果按桶号升序展平为提交次序；同一绘制项集合与相机参数产生逐项相同的提交次序，与提交先后无关；深度相同的项按编号稳定。
终态、快照与统计：
⑩ Commit 每次最多写入单帧提交预算个绘制项，从上次游标继续；未写入位置保留上一帧绘制列表对应内容；全部写完后封存该帧，Current 返回封存结果。
⑪ 封存后重复 Commit 返回同一绘制列表且不改变游标；Pending 返回尚未写入的绘制项数；Stats 返回帧数、本帧绘制项数、桶数、已执行状态切换数、待写入数与拒绝数。
⑫ 快照保留配置、帧号、绘制项、桶表、展平次序、提交游标、当前列表与上一帧列表；恢复后从游标继续提交，不重复写入已提交项；空载荷或无法识别载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：须给出远近物体的桶号与提交次序、同桶两种材质的切段结果，以及中断恢复后继续提交的尾部编号。

硬约束：
- 确定性/顺序：同一绘制项集合与同一相机参数必须产生逐项相同的提交次序，深度相同的项按编号稳定。
- 上限/预算：深度桶数、状态切换次数与单帧提交项数各有硬上限，超限项按上述规则并入末桶或末组。
- 并发/原子：一次提交要么全部登记要么全部不登记。
- 快照/恢复：快照必须保留展平次序与提交游标，恢复后不重复写入已提交项。

## 运行方式

```bash
go test ./...
```
