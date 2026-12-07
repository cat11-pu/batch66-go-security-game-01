# batch66-go-safety-sys-07

模块路径：`gsb/batch66-go-safety-sys-07`
包名：`task`
实现文件：`dir_cookie_cursor.go`
用例目录：`tests/`

## 题面

目录流的位置 cookie 必须始终只归属签发它的流、只能向前推进，并在目录代际变化或流关闭时整段失效；任何失效、越界或跨流使用都必须在读取前失败关闭，且不移动任何流的位置。

失败边界：目录遍历服务连续读取时出现条目丢失和重复：调用方拿着上次的位置继续读，目录在这期间新增了文件，新文件没有出现，旧文件却被读了两次；另一个调用方把同一个位置交给两个目录流使用，两边都返回成功，谁也说不清哪一个位置才算数，目录视图之间的隔离因此失效。

实现位置：模块 `gsb/batch66-go-safety-sys-07`，文件 `dir_cookie_cursor.go`，包名 `task`，核心类型 `DirCookieCursor`。对外接口保持不变：NewDirCookieCursor(cfg DirCursorConfig) *DirCookieCursor；Config() DirCursorConfig；CreateDir(dirID string, entries []string) error；AddEntry(dirID, name string) (int, error)；RemoveEntry(dirID, name string) (int, error)；Open(dirID string) (StreamID, error)；Close(stream StreamID) error；ReadDir(stream StreamID, prev Cookie, max int) (DirBatch, error)；Seek(stream StreamID, target Cookie) error；Position(stream StreamID) (Cookie, error)；Generation(dirID string) (int, error)；Stats() DirCursorStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 目录标识与条目名都必须非空；同一次创建中出现重复条目、空条目或空载荷返回 ErrInvalidRequest；重复创建目录返回 ErrDirExists；未知目录的增删与代际查询返回 ErrDirNotFound；删除不存在的条目返回 ErrEntryNotFound，新增已存在的条目返回 ErrEntryExists。
② Open 为目录分配递增的流标识，新流位置位于当前代际（初始为 1）的起点；Position 返回该位置的完整 cookie；未知目录返回 ErrDirNotFound。
③ 首次读取传入零 cookie，从起点最多取出上限条条目；返回的 Next cookie 必须带目录、代际、偏移和所属流，调用方下一次读取必须原样带回。

转换与判定：
④ cookie 与签发它的流绑定；另一个流拿来使用返回 ErrCookieForeign，且两个流的位置都不移动。
⑤ cookie 只能向前：用较早偏移读取返回 ErrCookieBackward；Seek 只接受同目录、同代际且不小于当前位置的偏移，越界或目录不符返回 ErrInvalidRequest，代际不符返回 ErrCookieStale。
⑥ 单次读取条数不得超过 MaxBatch，超过返回 ErrBatchBudget；请求条数为零或负数返回 ErrInvalidRequest；读到末尾返回空条目并置 EOF，Next 停在末偏移不再前移。
⑦ 目录条目增删使代际加一，此前签发的全部 cookie 同时失效；用失效 cookie 读取返回 ErrCookieStale，已准备的条目整段丢弃，不返回半条记录。
⑧ 失效后该流的位置回到新一代际起点；从头读取必须看到完整的新条目序列，既不跳过任何条目，也不重复已读条目。
⑨ 关闭流使该流全部 cookie 失效；关闭后的读取、定位和再次关闭都返回 ErrStreamClosed；未关闭的流之间互不影响。
⑩ 目录增删次数受 MaxCookieGeneration 封顶，到达上限后的增删返回 ErrGenerationBudget，条目内容与代际都保持不变。

终态、快照与统计：
⑪ 快照保留目录内容、当前代际、流标识与每个流的当前位置；恢复后位置、代际与统计与原状态一致，并能从原 cookie 继续读取；Stats 返回目录数、条目总数、流总数、打开流数、读取次数、失效读取次数与关闭流数。
⑫ Restore 拒绝空载荷和无法识别的载荷并返回 ErrBadSnapshot，拒绝时现有目录、流与位置全部保持不变。

验收口径：验收时需要给出目录修改前后的读取序列、失效后从起点重读得到的完整条目列表，以及两个流交叉使用位置时可供审计的拒绝计数。

硬约束：
- 并发/原子：目录修改与 cookie 失效判定落在同一序列点，不得出现已修改但 cookie 仍有效的中间态。
- 快照/恢复：快照覆盖代际与流位置，恢复后不得重新发放旧代际的 cookie。
- 确定性/顺序：位置只允许单调前进，回退请求拒绝且游标不动。
- 上限/预算：单次读取条数与目录代际数都封顶，封顶后失败关闭而不是截断或回绕。

## 运行方式

```bash
go test ./...
```
