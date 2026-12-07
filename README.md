# batch66-go-game-render-09

模块路径：`gsb/batch66-go-game-render-09`
包名：`task`
实现文件：`mesh_surface_emitter_sampler.go`
用例目录：`tests/`

## 题面

同一网格、方向、帧号、请求数量与种子下，逐样本三角形、重心坐标、位置与法线唯一确定，跨帧顺延不改写已取样本。

失败边界：网格表面发射粒子时，密集区过亮而细长三角几乎无样本；背向发射方向表面仍被取到点；样本数稍大就整帧停顿，下一帧又从零开始。

实现位置：模块 `gsb/batch66-go-game-render-09`，文件 `mesh_surface_emitter_sampler.go`，包名 `task`，核心类型 `MeshSurfaceEmitterSampler`。对外接口保持不变：NewMeshSurfaceEmitterSampler(cfg EmitConfig) *MeshSurfaceEmitterSampler；Config() EmitConfig；SetMesh(triangles []Triangle) error；SetDirection(dir Vec3) error；BeginFrame(frameID, count int) error；Emit() ([]SurfaceSample, error)；Pending() int；Stats() EmitStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

落地规则：
初始与登记：
① SetMesh 要求至少一个三角形，顶点与法线必须有限，否则返回 ErrInvalidMesh；零面积三角形保留并占位。
② SetDirection 要求方向向量有限且长度为正，否则返回 ErrInvalidDirection；设置后按长度归一化。
③ BeginFrame 要求帧号非负、请求数非负；单帧采样预算为正、单样本重取上限非负、法线夹角上限在零到一百八十度之间，否则返回 ErrInvalidFrame 或 ErrInvalidConfig；新请求与未完成样本累加。
④ 绑定网格或设置方向后按三角形面积建立累积面积表，记录每个三角形在表中的区间端点；零面积三角形区间长度为零，编号仍占位。
转换与判定：
⑤ 朝向筛选按面法线与发射方向夹角判断，超限三角形权重降为零并从累积表排除；剩余权重重新归一。
⑥ 全部三角形被筛掉时退化为按原始面积采样，不产生零发射；没有任何正面积时 Emit 返回 ErrNoArea。
⑦ 每次 Emit 最多取单帧采样预算个样本；按取出数量在单位区间确定性分层，用分层值乘总权重后在累积面积表中二分定位三角形。
⑧ 三角形内取点用两个均匀随机数组成重心坐标，落在三角形外按反射折回；位置与法线按重心坐标插值，法线长度非零时归一化。
⑨ 取点恰落在三角形边上时归下一个相邻三角形，同点只接受一次；抽中三角形权重为零或面法线无效时最多重取有限次，次数用尽按下一个非零区间取点。
⑩ 取出的样本按全局递增编号记录，帧号取当前帧；样本一旦取出不得被后续帧改写，未完成请求留到下一帧继续。
终态、快照与统计：
⑪ 同一网格、方向、帧号、请求数量与种子必须产生逐样本相同的三角形、重心坐标、位置与法线；Stats 返回帧数、已取样本数、未完成样本数、被筛三角形数与重新取点次数。
⑫ 快照保留配置、网格、方向、累积面积表代次、帧号、未完成请求数、全局样本编号与已取样本；恢复后 Pending 与 Stats 与原实例一致，后续 Emit 不重复已完成样本；空载荷或无法识别载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：须给出面积比三比一的三角形样本计数、背向三角形被筛掉后的样本归属，以及中断恢复前后的样本编号连续性。

硬约束：
- 确定性/顺序：同一网格、同一方向、同一帧号、同一请求数量与同一种子必须产生逐样本相同的三角形、重心坐标、位置与法线，不得依赖取点调用的先后。
- 上限/预算：单帧采样数与单三角形重新取点次数各有硬上限，超预算样本顺延到下一帧且不改写已取样本。
- 并发/原子：朝向筛选与累积面积表必须整表生效，不允许一部分三角形用旧权重、另一部分用新权重。
- 快照/恢复：快照必须保留累积面积表代次与全局样本编号，恢复后不重复已完成的样本。

## 运行方式

```bash
go test ./...
```
