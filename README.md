# batch66-go-game-render-08

模块路径：`gsb/batch66-go-game-render-08`
包名：`task`
实现文件：`block_texture_encoder.go`
用例目录：`tests/`

## 题面

同一纹理、目标格式与配置下，逐块端点、索引与输出字节唯一确定，量化后索引与误差都以量化端点重算为准。

失败边界：同一张渐变贴图在近景出现明显色带，纯色区边缘却有轻微色偏；端点按目标位宽收窄后，同一块颜色忽明忽暗；编码耗时随块数增长而失控。

实现位置：模块 `gsb/batch66-go-game-render-08`，文件 `block_texture_encoder.go`，包名 `task`，核心类型 `BlockTextureEncoder`。对外接口保持不变：NewBlockTextureEncoder(cfg EncodeConfig) *BlockTextureEncoder；Config() EncodeConfig；BeginFrame(frameID, width, height int) error；SetPixels(pixels []RGBA) error；Encode() (EncodeResult, error)；Block(blockX, blockY int) (EncodedBlock, bool)；Decode() ([]RGBA, error)；Stats() EncodeStats；Snapshot() ([]byte, error)；Restore(data []byte) error；Reset()。

落地规则：
初始与登记：
① BeginFrame 要求帧号非负、宽高为正且都是四的倍数，否则返回 ErrInvalidFrame 或 ErrInvalidSize；量化级别至少为二、端点位宽在一到八之间、块预算与候选尝试预算为正、误差阈值非负，否则返回 ErrInvalidConfig。
② SetPixels 必须在 BeginFrame 之后，长度等于宽乘高；缺帧返回 ErrNoFrame，长度不符返回 ErrInvalidPixels；一次设置要么整体生效，要么完全不改变已载入像素。
③ 像素按行优先切成四乘四块，块记录按先行后列顺序排列，块坐标从零开始；Encode 要求已载入像素，否则返回 ErrNoPixels。
转换与判定：
④ 每个块生成两组端点候选：第一组取块内各通道最小值与最大值；第二组取块内均值最远像素为起点，再取距起点最远像素为终点；块内全同色时两组端点相等。
⑤ 对每组候选，把十六个像素投影到两端点连线得零到一参数，按参数分配到固定数量量化级别，再用量化后级别颜色重建像素并累计平方误差，误差按十六个像素的三个颜色通道取均值。
⑥ 端点按目标位宽量化后，必须用同一组量化端点重新计算索引，不能沿用未量化端点的索引；重建与误差也以量化端点为准。
⑦ 两组候选取误差较小者；误差相等取第一组；两组都超过误差阈值时保留第一组并标记高误差，否则不标记。
⑧ 目标格式含透明度时，端点与索引只作用于颜色通道，透明度按块内最大值单独写入，不参与投影与误差。
⑨ 每块最多尝试的候选组数受预算约束；每帧完整尝试的块数也受预算约束；超出块预算或候选预算只允许一组时，该块只走第一组候选并在块记录上标记为缩减。
⑩ 纯色块两端点相等时索引全部取零，投影分母为零按零参数处理，不做除法。
终态、快照与统计：
⑪ Encode 幂等：同一帧重复调用返回同一组块与统计，不重复累计块数；Block 按块坐标返回已编码块，越界返回 false；Decode 只从已编码块重建整幅像素，未编码时返回错误；Stats 返回帧数、块数、高误差块数、缩减块数与输出字节数。
⑫ 快照保留配置、帧号与尺寸、像素平面、已编码块与统计；恢复后 Block、Decode 与 Stats 与原实例一致；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：须给出纯色块与渐变块的重建颜色、两组候选的误差差值与缩减块数量，以及快照恢复前后的解码像素差。

硬约束：
- 确定性/顺序：同一纹理、目标格式与配置必须产生逐块相同的端点、索引与输出字节，与候选尝试先后无关。
- 上限/预算：每块候选尝试次数与单帧完整编码块数各有硬上限，超预算块只走首组候选，不做部分优化。
- 并发/原子：一次像素设置要么全部生效要么全部不生效。
- 快照/恢复：快照必须保留已编码块与像素平面，恢复后 Block、Decode 与 Stats 保持一致。

## 运行方式

```bash
go test ./...
```
