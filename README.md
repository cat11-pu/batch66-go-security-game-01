# batch66-go-game-dev-15

模块路径：`gsb/batch66-go-game-dev-15`
包名：`task`
实现文件：`replication_cadence_arbiter.go`
用例目录：`tests/`

## 题面

每帧只同步相位到点的实体，同一实体同一相位只同步一次；关键事件立即同步并重置相位，类别切换只在下一周期边界生效，超预算条目降频补发而不是丢弃。

失败边界：分级同步上线后，同一帧里高优先级实体挤掉了低优先级实体，低优先级实体连续多帧没有更新；关键事件发生后，实体仍按原相位等到下一次周期才同步；类别切换立即生效，导致本周期内同一实体被两个类别各同步一次。

实现位置：模块 gsb/batch66-go-game-dev-15，文件 replication_cadence_arbiter.go，包名 task，核心类型 ReplicationCadenceArbiter。对外接口保持不变：NewReplicationCadenceArbiter(cfg CadenceConfig) *ReplicationCadenceArbiter；Config() CadenceConfig；RegisterClass(spec ClassSpec) error；RegisterEntity(spec EntitySpec, frame int) error；SwitchClass(entityID, classID string, frame int) error；PhaseOf(entityID string) (int, error)；NextDue(entityID string) (int, error)；KeyEvent(entityID string, frame int) (SyncItem, error)；Tick(frame int) (SyncBatch, error)；Pending() []string；Stats() CadenceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 配置要求：MaxPerFrame、MinInterval、MaxInterval 与 TierCount 都为正且 MaxInterval 不小于 MinInterval，否则注册类别返回 ErrInvalidConfig。
② 类别要求标识非空、间隔落在 MinInterval 到 MaxInterval 之间、优先级不小于零，否则返回 ErrInvalidRequest；重复类别返回 ErrClassExists。
③ 实体要求标识非空、类别存在、注册帧不小于零，否则返回 ErrInvalidRequest 或 ErrClassNotFound；重复实体返回 ErrEntityExists。
④ 相位由实体标识派生，取值在零到类别间隔减一之间；NextDue 是大于等于注册帧且与相位对齐的下一帧；未知实体返回 ErrEntityNotFound。
转换与判定：
⑤ Tick 只同步 NextDue 不大于当前帧的实体，同一实体同一相位只同步一次；同步后 NextDue 按当前间隔推进到当前帧之后。
⑥ 同一帧多个实体按类别优先级从高到低发送，优先级相同按实体标识升序；帧只能前进，回退返回 ErrFrameOrder，负帧返回 ErrInvalidRequest。
⑦ 单帧发送条目数受 MaxPerFrame 约束；超出的实体进入 Deferred，不丢弃，留到下一相位补发。
⑧ 出现超预算时，Deferred 实体所属类别降一档，档位不超过 TierCount，间隔按档位放大且不超过 MaxInterval；降频只影响后续相位，不改变本次已发送条目。
⑨ KeyEvent 立即发送该实体并重置相位，返回 Immediate 为真的条目；关键事件不占用 Tick 的带宽预算。
⑩ SwitchClass 要求实体与目标类别都存在；目标与当前类别相同视为成功；切换在下一周期边界生效，本周期仍按旧类别的间隔与优先级。
终态、快照与统计：
⑪ Pending 返回最近一次 Tick 留下的待补发实体，按标识升序；没有待补发时返回空列表；Stats 返回 Tick 次数、发送数、立即发送数、待补发数、降频次数与拒绝数。
⑫ 快照必须保留类别表、实体类别、相位、档位、待补发集合与计数；恢复后 NextDue、PhaseOf 与后续 Tick 结果一致；空载荷或非法载荷返回 ErrBadSnapshot 且状态不变。

验收口径：验收时交回超预算帧的已发送与待补发名单、关键事件前后的相位变化，以及类别切换跨周期时的发送类别。

硬约束：
- 并发/原子：相位重置与同步结果在同一步写入，关键事件不会留下半次同步。
- 快照/恢复：快照保留类别表、实体类别、相位、档位、待补发集合与计数，恢复后 NextDue、PhaseOf 与后续 Tick 结果一致，非法载荷返回 ErrBadSnapshot 且状态不变。
- 确定性/顺序：同一实体同一相位只同步一次，同帧多实体按类别优先级与标识排序；发送顺序与相位只由类别表、实体标识与帧决定，同一帧序列在任何调用顺序下一致。
- 上限/预算：单帧条目数、类别间隔与降频档数受上限约束，超出按降频处理而不是丢弃。

## 运行方式

```bash
go test ./...
```
