# batch66-go-game-dev-08

模块路径：`gsb/batch66-go-game-dev-08`
包名：`task`
实现文件：`scene_chunk_lease.go`
用例目录：`tests/`

## 题面

场景块只有租约清零且卸载请求已登记后才完成卸载并推进代际；租约绑定驻留代际，每帧在字节与块数预算内按优先级准入加载。

失败边界：场景分块在切换区域时出现了三类异常：某块已经被卸载，物理侧却还拿着旧租约在写入；一块刚重新加载，旧代际的租约释放把新代际的引用计数扣成了负数；每帧加载预算只够一块时，排在最前面的高优先级块超出预算，整帧却一块都没装上。

实现位置：模块 `gsb/batch66-go-game-dev-08`，文件 `scene_chunk_lease.go`，包名 `task`，核心类型 `SceneChunkLease`。对外接口保持不变：NewSceneChunkLease(cfg SceneConfig) *SceneChunkLease；Config() SceneConfig；SetFrame(frame int) error；Frame() int；RegisterChunk(chunkID string, sizeBytes int) error；RequestLoad(chunkID string, priority int, requestSeq int64) error；LoadFrame() (FrameLoadResult, error)；AcquireLease(chunkID, holder string) (LeaseTicket, error)；ReleaseLease(ticket LeaseTicket) error；RequestUnload(chunkID string) (UnloadTicket, error)；Chunk(chunkID string) (ChunkInfo, bool)；LeaseCount(chunkID string) int；Stats() SceneStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 场景块标识必须非空、字节大小必须为正；重复登记返回 ErrChunkExists，未知块返回 ErrChunkNotFound。
② 加载请求要求块存在、优先级非负、请求序号为正；同一请求序号只登记一次，重复返回 ErrDuplicateRequest；同一块已有待准入请求时返回 ErrRequestPending。
③ 已驻留的块不能再请求加载，返回 ErrChunkResident；卸载挂起期间请求加载返回 ErrUnloadPending。
转换与判定：
④ 帧号只能前进：SetFrame 接受非负且不小于当前帧的值，回退返回 ErrFrameRegression，负数返回 ErrInvalidFrame。
⑤ LoadFrame 在每帧的字节预算与块数预算内准入：按优先级从高到低扫描，同优先级按请求序号升序；准入的块立刻驻留，首次加载的代际为 1。
⑥ 装不下的请求本帧跳过并留在待准入序列中，原次序不变，下一帧仍可参与；被跳过的请求不消耗预算。
⑦ 租约只发给已驻留且未挂起卸载的块；持有方只能是 physics、render、ai、audio 之一，其他值返回 ErrInvalidHolder。
⑧ 每次授予租约分配递增的票据编号，并把租约绑定到该块当前的驻留代际；同一块同一代际可以同时持有多张租约。
⑨ 释放租约要求票据仍然有效且代际与当前驻留代际一致；重复释放、票据未知或代际不符都返回 ErrLeaseExpired，租约计数不变。
⑩ 卸载请求要求块已驻留；已有租约时进入卸载挂起并返回未完成票据，挂起期间新租约一律拒绝，已有租约仍可释放；没有任何租约时立即完成卸载并把代际加一。
⑪ 块卸载完成后才能重新加载，重新加载沿用加一后的代际；同一块同一时刻只有一个驻留代际，卸载完成前不会出现新代际的数据。
终态、快照与统计：
⑫ 快照保留帧号、块状态与代际、有效租约票据、待准入请求与已用请求序号；恢复后帧号、代际和票据编号从原值继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：验收要交出旧代际租约释放后的新代际租约计数、一帧预算只够一块时的准入结果，以及快照恢复前后的驻留代际对照。

硬约束：
- 并发/原子：块状态切换、租约计数与卸载完成必须在同一步完成，不能出现已卸载但租约仍有效的中间态。
- 快照/恢复：帧号、代际与票据编号必须随快照往返，恢复后不得回到旧值。
- 确定性/顺序：租约、加载请求与卸载票据都绑定驻留代际，代际不符一律拒绝且不改变计数。
- 上限/预算：每帧的字节数与块数有硬上限，跳过的请求保留原次序到下一帧。

## 运行方式

```bash
go test ./...
```
