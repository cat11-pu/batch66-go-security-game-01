# batch66-go-game-av-05

模块路径：`gsb/batch66-go-game-av-05`
包名：`task`
实现文件：`subtitle_bidi_reorderer.go`
用例目录：`tests/`

## 题面

字幕行的视觉顺序只由字符分类、基础方向与嵌套栈裁决决定，右向段按方向反转、成对括号按镜像表替换；同一行与同一基础方向必须给出逐字符相同的顺序。

失败边界：同一行字幕在右向语言环境里显示时，数字串被倒序，括号方向相反，行首的纯符号行还继承了上一行不该有的方向。带嵌套方向控制符的行在中途截断后，剩余字符全部被并入最内层。

实现位置：模块 `gsb/batch66-go-game-av-05`，文件 `subtitle_bidi_reorderer.go`，包名 `task`，核心类型 `SubtitleBidiReorderer`。对外接口保持不变：NewSubtitleBidiReorderer(cfg BidiConfig) *SubtitleBidiReorderer；Config() BidiConfig；ClassifyRune(ch rune) CharClass；MirrorRune(ch rune) (rune, bool)；LoadLine(line string) error；Step() (StepReport, error)；Finish() (ReorderResult, error)；ReorderLine(line string) (ReorderResult, error)；Runs() []DirectionRun；Stats() BidiStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 字符分为强左向、强右向、中性、数字与控制五类；希伯来与阿拉伯字母算强右向，其他字母算强左向，数字单独成类，方向控制符单独成类。
② 行内第一个强字符决定基础方向；整行没有强字符时沿用上一行的基础方向，首行默认为左向；基础方向在整行处理完成后更新。
转换与判定：
③ 左向嵌入与左向覆盖压入左向层，右向嵌入与右向覆盖压入右向层，终止符弹出当前层；覆盖层内的字符按覆盖方向处理。
④ 嵌套深度达到 MaxDepth 后，再遇到压栈控制符按普通中性字符处理并保留在输出中；深度为零时遇到终止符直接忽略，不产生字符。
⑤ 行末仍未配对的压栈控制符按已闭合处理，其后的字符不会因为缺少终止符而丢失。
⑥ 数字串按弱左向处理并保持正序，串内的小数点与千位分隔符不打断数字串；单个数字与其后的符号归入同一段。
⑦ 中性字符归入同层内最近的前一个强段方向；同层内其前面没有强字符时取该层方向。
⑧ 每层先合并连续同向字符为文本段，再与子层块一起排序：右向层反转段与子块的次序，左向层保持次序；文本段内部为右向时反转字符次序。
⑨ 右向文本段输出时按镜像表替换成对括号，左向文本段不镜像；镜像次数计入统计。
⑩ 单行字符数超过 MaxRunesPerLine 时 LoadLine 返回 ErrLineTooLong 且不装载该行；未装载时 Step 与 Finish 返回 ErrNoLine，字符未全部消费时 Finish 返回 ErrLineIncomplete。
⑪ 同一行与同一基础方向必须产生逐字符相同的视觉顺序；两个独立实例按相同顺序处理必须得到相同结果。
终态、快照与统计：
⑫ 快照必须包含上一行基础方向、当前行、字符游标、方向栈、字符分类表与统计；恢复后从下一个字符继续；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有状态不变。

验收口径：须给出右向行中数字串与括号的视觉顺序、嵌套控制符弹栈后的段次序，以及超深控制符被当作中性字符时的最大深度。

硬约束：
- 确定性/顺序：同一行与同一基础方向必须逐字符确定。
- 上限/预算：嵌套深度与单行字符数各有硬上限，超限控制符按中性字符处理、超长行整行拒绝。
- 快照/恢复：方向栈、段表与字符游标必须随快照往返，恢复后从下一个字符继续。

## 运行方式

```bash
go test ./...
```
