# batch66-go-game-av-01

模块路径：`gsb/batch66-go-game-av-01`
包名：`task`
实现文件：`doppler_attenuation_mixer.go`
用例目录：`tests/`

## 题面

声源速率只由相对听者的视线速度分量决定，距离增益只由距离与近场半径决定，两者都按固定步长斜坡逼近目标值而不越过；同一姿态与帧号必须得到同一结果。

失败边界：听者在关卡里移动时，靠近的声源没有变尖，远处的声源却仍按原来的音量播放。同一个声源转身之后音量突然跳变，并伴随明显爆音。把播放头拉回同一帧重跑，得到的结果与上一次不一致。

实现位置：模块 `gsb/batch66-go-game-av-01`，文件 `doppler_attenuation_mixer.go`，包名 `task`，核心类型 `DopplerAttenuationMixer`。对外接口保持不变：NewDopplerAttenuationMixer(cfg MixerConfig) *DopplerAttenuationMixer；Config() MixerConfig；SetListener(pos, vel Vec3) error；RegisterSource(id string, pos, vel Vec3, refGain float64) error；SetSourcePose(id string, pos, vel Vec3) error；RemoveSource(id string) error；UpdateFrame() (FrameReport, error)；SourceState(id string) (SourceState, bool)；Sources() []SourceState；Stats() MixerStats；Frame() uint64；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 声源标识不能为空，参考增益必须为正；重复登记返回 ErrSourceExists，未知声源返回 ErrSourceNotFound；登记后速率与高频吸收系数为一，增益等于参考增益，已更新帧号为零。
② 听者与声源的位置和速度都可逐帧改写；SetListener 与 SetSourcePose 只改姿态、不推进帧号，改写未知声源返回 ErrSourceNotFound。
转换与判定：
③ 每帧把声源相对听者的速度投影到两者连线上，朝向听者的分量决定多普勒因子：接近时因子大于一，远离时小于一，静止时恰为一；两者重合时该分量按零处理。
④ 因子受上下限钳制，达到边界后不再随速度继续变化；每次更新只按固定步长向目标靠近，剩余差距小于步长时直接落到目标，不得越过。
⑤ 距离增益按反平方随距离下降，距离越近增益越大，但不得超过参考增益；距离小于或等于近场半径时按近场半径代入，听者与声源重合时保持参考增益。
⑥ 距离超过近场半径后，高频段再乘一个随距离下降的吸收系数；近场半径以内吸收系数为一；吸收系数与增益一样按步长斜坡逼近。
⑦ 只有速率、增益或吸收系数的目标与当前值之差超过阈值时才安排更新；未超过阈值的声源保持上一帧的值，并计入本帧跳过数。
⑧ 每帧最多更新 FrameBudget 个声源，从上次停下的位置按登记顺序继续挑选，预算用尽即停止；未轮到的声源保持上一帧的值，下一帧接着处理。
⑨ 同一听者与声源姿态、同一帧号必须产生逐声源相同的结果；两个独立实例按相同顺序调用必须得到完全相同的状态。
终态、快照与统计：
⑩ 移除声源后其占用消失，再次以同一标识登记按新声源处理；移除未知标识返回 ErrSourceNotFound 且不改变统计。
⑪ 快照必须包含帧号、听者姿态、每个声源的当前值、目标值、斜坡进度、已更新帧号与预算游标；恢复后从下一帧继续，不得重放已消耗的帧；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
⑫ Stats 返回声源数、已推进帧数、累计更新次数、末尾仍待更新数与预算用尽次数，Frame 返回已推进的帧数。

验收口径：须给出接近与远离两种姿态的速率对比、两个距离档的增益与吸收系数，以及预算用尽时的待更新计数和恢复后的首帧状态。

硬约束：
- 确定性/帧序：同一姿态与帧号下的更新顺序必须确定。
- 上限/预算：单帧更新声源数受预算约束，超限只推迟而不跳过声源。
- 快照/恢复：速率、增益目标与斜坡进度必须随快照往返，恢复后不得重复消费同一帧。

## 运行方式

```bash
go test ./...
```
