# batch66-go-game-av-02

模块路径：`gsb/batch66-go-game-av-02`
包名：`task`
实现文件：`wavetable_oscillator_bank.go`
用例目录：`tests/`

## 题面

每个声部的相位只按自身频率独立推进，波表层只由基频相对基准频率的对数位置决定，复音占用只在新发声时改变；相同音色、频率与采样序号必须给出逐样本相同的输出。

失败边界：高音区的和弦出现明显金属味，频谱上能听到不该存在的低频镜像。同时按下的声部超过上限后，已有声部被新请求顶掉，长音突然中断。恢复播放时相位又跳回起点，同一声部两段音频接不上。

实现位置：模块 `gsb/batch66-go-game-av-02`，文件 `wavetable_oscillator_bank.go`，包名 `task`，核心类型 `WavetableOscillatorBank`。对外接口保持不变：NewWavetableOscillatorBank(cfg OscillatorConfig) *WavetableOscillatorBank；Config() OscillatorConfig；RegisterTone(name string, baseFrequency float64, layers []WavetableLayer) error；ToneInfo(name string) (ToneInfo, bool)；NoteOn(tone, voiceID string, frequency float64) (VoiceInfo, error)；NoteOff(voiceID string) error；Render(samples int) ([]float64, error)；VoiceInfo(voiceID string) (VoiceInfo, bool)；ActiveVoices() []VoiceInfo；Stats() OscillatorStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 音色名不能为空，基频必须为正，至少一层波表；同一音色各层采样数必须一致，且长度不小于二、不超过 MaxWavetableSamples；层序号必须唯一且非负；重复音色返回 ErrToneExists，其余非法登记返回 ErrInvalidRequest。
② 发声必须引用已登记音色，声部标识不能为空且不能重名；频率必须大于零且不超过采样率的一半；音色不存在返回 ErrToneNotFound，声部重名返回 ErrVoiceExists，参数非法返回 ErrInvalidRequest。
③ 同时发声的声部数受 MaxVoices 约束，超限的新请求返回 ErrPolyphonyExceeded，不抢占已有声部，占用表保持不变，被拒绝次数计入统计。
转换与判定：
④ 按基频相对于音色基准频率的对数位置选择层；位置恰在两层边界时取较低层；低于最低层时用最低层，高于最高层时用最高层。
⑤ 相邻两层都存在时，按频率在两层之间的位置做线性交叉淡化，权重从零到一；两层共用该声部唯一的相位，不各自推进。
⑥ 每个声部维护独立相位，按频率、波表长度与采样率逐样本推进并对实际波表长度取模，回绕时保留小数部分；波表长度不是二的幂时也按实际长度取模。
⑦ 读取时取当前相位向下取整的下标与其下一个下标，下一个下标回绕到零，两点之间按小数部分线性插值。
⑧ 每个采样点的输出为所有活动声部之和；单个声部的输出为其选中层按交叉淡化权重合成的值。
⑨ 单样本波表读取次数受 ReadBudgetPerSample 约束；交叉淡化需要两次读取而预算不足时只使用较低层，不能在预算之外额外读取。
⑩ Render 的采样数必须为正，否则返回 ErrInvalidRequest；渲染推进各声部相位与存活采样数，返回长度等于请求数的切片；相同音色、频率与采样序号的输出必须一致。
终态、快照与统计：
⑪ 快照必须包含已登记音色、全部声部的音色、频率、相位、存活采样数与累计渲染采样数；恢复后从下一个采样继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。
⑫ Stats 返回音色数、活动声部数、累计渲染采样数与被拒绝的发声请求数；NoteOff 移除声部并释放复音名额，未知声部返回 ErrVoiceNotFound。

验收口径：须给出八度切换前后的层选择结果、两个声部同频同相时的逐样本输出，以及复音上限被触发时的占用表与被拒计数。

硬约束：
- 确定性/顺序：同一音色、频率与采样序号必须逐样本得到相同输出。
- 上限/预算：复音数与单样本波表读取次数各有硬上限，超限发声被拒绝且占用表不变。
- 快照/恢复：声部相位、当前层与占用表必须随快照往返，恢复后从下一个采样继续。

## 运行方式

```bash
go test ./...
```
