# batch66-go-game-render-05

模块路径：`gsb/batch66-go-game-render-05`
包名：`task`
实现文件：`cube_shadow_face_planner.go`
检查目录：`tests/`

## 题面

每个方向只对应一个主面，面索引与面内坐标只由方向与固定轴序决定；棱附近按主面与一个邻面混合，面表代次变化后旧结果不可查。

失败边界：点光源阴影在两个立方体面的对角线上出现一条亮缝，接收点靠近棱时只采到主面；光源位置或分辨率变化后，旧面表仍被引用，深度整体错位。同一方向连续规划两次得到不同面索引，靠近棱的接收点在两帧之间忽明忽暗，接收点密集时旧缓存还会命中失效的面表。

实现位置：模块 `gsb/batch66-go-game-render-05`，文件 `cube_shadow_face_planner.go`，包名 `task`，核心类型 `CubeShadowFacePlanner`。对外接口保持不变：NewCubeShadowFacePlanner(cfg ShadowConfig) *CubeShadowFacePlanner；Config() ShadowConfig；SetLight(pose LightPose) (int, error)；SetResolution(resolution int) error；FaceTable() (FaceTableInfo, bool)；Plan(dir Vec3) (SamplePlan, error)；PlanBatch(dirs []Vec3) ([]SamplePlan, error)；Neighbor(face, edge int) (int, error)；FaceBasis(face int) (right, up, forward Vec3, err error)；Cursor() int；Reset() error；Invalidate() int；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() ShadowStats。

落地规则：
初始与登记：
① 光源半径必须为正，否则返回 ErrInvalidLight；登记成功后建立六面表并返回递增代次。
② 面分辨率限制在一到上限之间，越界返回 ErrResolutionLimit；未登记光源时改分辨率返回 ErrNoLight；分辨率变化使整张面表失效并重建。
转换与判定：
③ 面索引按方向绝对值最大的分量与符号确定：正 X、负 X、正 Y、负 Y、正 Z、负 Z 依次为零到五。
④ 三个分量绝对值相等时按 x、y、z 轴序取第一个，不按符号交替。
⑤ 面内坐标把方向投影到该面平面，由主轴分量归一，另两个分量按固定基向量投影，两个分量都为零时取零，结果不超出负一到一；面内坐标按立方体面朝向约定：正 X 面 u 沿负 Z、v 沿正 Y；负 X 面 u 沿正 Z、v 沿正 Y；正 Y 面 u 沿正 X、v 沿负 Z；负 Y 面 u 沿正 X、v 沿正 Z；正 Z 面 u 沿正 X、v 沿正 Y；负 Z 面 u 沿负 X、v 沿正 Y。
⑥ 面内坐标落在边缘带内时改为双面采样，混合权重取超出边缘带的份额并钳制到零到一；双面混合只读取主面与一个邻面；恰好落在边缘带边界时按带内处理，权重取边界值而不跳变。
⑦ 邻面按固定邻面表取，四条边按 u 正方向、u 负方向、v 正方向、v 负方向依次编号零到三；接缝混合不增加额外面遍历次数，单点采样数不超过 SamplesPerPoint，SamplesPerPoint 为一表示只取主面；非法面或边返回 ErrInvalidFace 或 ErrInvalidEdge。
⑧ 接缝混合所需邻面采样缺失时只按存在面取值，权重和不为一时重新归一。
⑨ PlanBatch 要么全部成功并推进游标，要么一个计划都不返回、游标不变，批量中的非法方向在下标处终止。
⑩ 光源或分辨率变化以及显式失效都会使代次加一并把游标归零，旧代次的面表与计划不再可查，代次只增不减。
终态、快照与统计：
⑪ 快照保留光源位姿、分辨率、代次与游标，恢复后从下一个接收点继续；恢复后的代次与分辨率必须与快照一致；Stats 汇总当前代次、累计规划数、接缝命中数与失效次数，失效不清零累计规划数；无法识别的载荷返回 ErrBadSnapshot，且面表与游标保持不变。
⑫ Reset 清空面表与游标，代次归零；之后再规划返回 ErrNoLight；Reset 后再次登记光源从一代重新开始。

验收口径：核对六个轴向的面索引、对角方向的双面混合权重、分辨率变化前后的代次与游标，以及批量中途失败后的游标。

硬约束：
- 快照/恢复：面表代次、光源位姿与接收点游标随快照往返，恢复后不重复计算已完成的点。
- 确定性/顺序：同一光源、同一方向与同一面分辨率必须产生逐点相同的面索引、面内坐标与混合权重。
- 上限/预算：单点采样数与面分辨率各有硬上限，接缝混合不增加额外面遍历次数。

## 运行方式

```bash
go test ./...
```
