# batch66-go-game-render-01

模块路径：`gsb/batch66-go-game-render-01`
包名：`task`
实现文件：`subdivision_surface_refiner.go`
检查目录：`tests/`

## 题面

细分结果的面数、顶点编号与位置只由网格拓扑、折痕与深度决定，每层整层提交或完全不提交，与登记名和起点无关。

失败边界：同一块四边形网格连续细分两次后，第二次输出的面数与顶点编号和预期对不上，折痕边附近表面出现塌陷；换个登记名再细分，顶点顺序还会变化，下游缓存键失效。三角面拼成的壳体细分后形状面目全非，两相邻面的窄条在折痕处直接翻面。

实现位置：模块 `gsb/batch66-go-game-render-01`，文件 `subdivision_surface_refiner.go`，包名 `task`，核心类型 `SubdivisionSurfaceRefiner`。对外接口保持不变：NewSubdivisionSurfaceRefiner(cfg RefinerConfig) *SubdivisionSurfaceRefiner；Config() RefinerConfig；RegisterMesh(m MeshDescriptor) (int, error)；SetCrease(meshID string, edge EdgeKey, crease bool) error；CreaseEdges(meshID string) ([]EdgeKey, error)；SetDepth(meshID string, depth int) error；Depth(meshID string) (int, error)；Advance(meshID string) (SubdivisionResult, error)；Cursor(meshID string) (int, error)；Vertices(meshID string) ([]Vec3, error)；Faces(meshID string) ([]Face, error)；Reset(meshID string) error；Snapshot() ([]byte, error)；Restore(data []byte) error；Stats() RefinerStats。

落地规则：
初始与登记：
① 网格标识非空、至少一个面、每个面至少三个顶点、索引都在范围内且不允许为负；重复标识返回 ErrMeshExists，其余非法输入返回 ErrInvalidMesh。
② 深度只能在 1 到 MaxDepth 之间，越界返回 ErrDepthLimit；未知网格返回 ErrMeshNotFound；FaceBudget 非正表示不限制。
转换与判定：
③ 面点取该面全部顶点的算术平均；每个原始面在推进后都按边序拆成与边数相同的四边形；每个四边形的顶点依次为面点、当前边边点、下一个原顶点、下一条边边点。
④ 内部非折痕边的边点取两端点与相邻两个面点各四分之一，这里相邻面点指共享该边的两个面各自的面点；边界边或折痕边取两端点中点。
⑤ 同一条边既是边界边又被标记为折痕时只按边界中点处理，不叠加两种权重；边键按端点索引升序归一；标记不存在的边返回 ErrEdgeNotFound。
⑥ 原始顶点按邻接面数 n 更新：自权重 (n-3)/n，邻接面点平均占 1/n，邻接边中点平均占 2/n；邻接面数不超过 2 的顶点改按折痕顶点规则更新，自权重不取负值。
⑦ 折痕顶点只沿折痕相邻顶点按八分之一、八分之六、八分之一更新；折痕末端只有一个折痕邻点时，缺少的一侧用该顶点自身位置代入。
⑧ 新顶点编号固定为面点、边点、原顶点三组：面点按面序，边点按端点索引升序，原顶点保持原序，不依赖遍历起点。
⑨ 三角面先按面点规则拆成三个四边形，不保留原三角形状。
⑩ 推进前先算下一层面数，超过 FaceBudget 时整层不提交并返回 ErrFaceBudget，游标与网格停在上一层；预算判定在整层计算之前完成，失败时折痕标记与已有层级保持不变；到达深度上限继续推进返回 ErrDepthLimit。
终态、快照与统计：
⑪ Reset 回到原始网格并保留折痕标记；CreaseEdges 按端点升序列出当前标记；Stats 汇总网格数、折痕数、提交次数与当前顶点和面的总数。
⑫ 快照保留折痕标记、边点表、顶点新位置与层级游标，恢复后从下一层继续，不重放已提交层；空载荷或无法识别的载荷返回 ErrBadSnapshot，且现有内容保持不变。

验收口径：核对单四边形与封闭六面体推进一层后的面数和顶点个数、超预算时的游标状态、折痕边清单的排序结果，以及三角面壳体的面数变化。

硬约束：
- 并发/原子：同一网格的并发推进只能提交一层，其余请求得到深度上限错误。
- 快照/恢复：快照往返后层级游标不得回退，恢复后的统计计数与快照时刻一致。
- 确定性/顺序：同一网格、同一折痕标记与同一深度必须产生逐顶点、逐面相同的输出，编号与登记名无关。
- 上限/预算：深度与输出面数各有硬上限，超预算整层不提交。

## 运行方式

```bash
go test ./...
```
