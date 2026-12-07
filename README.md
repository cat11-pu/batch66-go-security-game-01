# batch66-go-safety-sys-12

模块路径：`gsb/batch66-go-safety-sys-12`
包名：`task`
实现文件：`unlinked_space_tally.go`
用例目录：`tests/`

## 题面

未链接文件的块在最后一个打开引用关闭前始终计入已用空间，账本按 inode 身份唯一登记，最后引用关闭与块归还同一临界区完成，账本、句柄与已用块始终一致。

失败边界：文件系统上删除仍在读写的大文件后，已用块数没有下降；最后打开句柄关闭后块数仍迟迟不降；重新挂载审计时账面占用比实际高出许多，而按原路径访问始终报路径不存在。根因是目录项删除、打开引用与块归还被当成三件独立的事。

实现位置：模块 `gsb/batch66-go-safety-sys-12`，文件 `unlinked_space_tally.go`，包名 `task`，核心类型 `UnlinkedSpaceTally`。对外接口保持不变：NewUnlinkedSpaceTally(cfg TallyConfig) *UnlinkedSpaceTally；Config() TallyConfig；CreateFile(path string, blocks int) (InodeID, error)；Open(path string) (FileHandle, error)；Write(handle FileHandle, blocks int) error；Close(handle FileHandle) error；Unlink(path string) error；Link(path string, inode InodeID) error；FileInfo(inode InodeID) (FileInfo, bool)；UnlinkedLedger() []UnlinkedEntry；Stats() SpaceStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 创建文件要求路径非空、块数为正且不超过单文件块数上限，否则返回 ErrInvalidRequest 或 ErrBlockBudget；重复路径返回 ErrPathExists；创建后块数立即计入已用空间。
② Open 对同一文件的多次打开返回不同句柄，路径不存在返回 ErrPathNotFound；文件信息中的打开引用数随之增加。
转换与判定：
③ Unlink 删除目录项；仍有打开引用时文件转入未链接账本，块数继续计入已用空间，链接数变为零；引用为零时立即归还块，不登记账本项。
④ 未链接文件不能再按路径打开，既有句柄仍有效；同一路径再次 Unlink 返回 ErrPathNotFound，账本不得新增重复项。
⑤ 最后引用关闭与块归还必须在同一临界区内完成；关闭后账本减项、已用块数下降，句柄不可再用并返回 ErrHandleClosed，未知句柄返回 ErrUnknownHandle。
⑥ 账本项按 inode 登记，同一 inode 只登记一次；账本项数与单文件块数分别受上限约束，账本满时返回 ErrLedgerFull，且不改变已用块数。
⑦ Write 只能增加块数，块数为零或负数返回 ErrInvalidRequest，超过单文件块数上限返回 ErrBlockBudget；写入后块数同步反映到已用空间与文件信息。
⑧ Link 只在最后引用关闭前允许，把链接数从零恢复为一，文件可按新路径重新打开；不存在的 inode 返回 ErrInodeNotFound，已归还的 inode 返回 ErrInodeReleased，新路径已存在返回 ErrPathExists。
终态、快照与统计：
⑨ FileInfo 返回 inode 的路径、块数、链接数、打开引用数与未链接状态；Stats 返回已用块、未链接块、活动文件数、打开句柄数、账本项数与累计归还块数。
⑩ 快照保留目录项、账本、句柄与全部计数器；恢复后句柄仍可用，Config 返回构造时配置；Restore 拒绝空载荷或无法识别载荷并返回 ErrBadSnapshot，失败时状态不变。
⑪ 未链接文件的追加写入继续计入该文件账本项与已用空间，不因目录项消失而漏记；重新链接后账本项移除，块数仍计入已用空间。
⑫ 打开引用已归零而目录项仍在处理的短暂状态不得产生第二个账本项；空间审计策略要求账本总额可见前不得提前归还块。

验收口径：给出删除仍打开文件前后的已用块与账本项变化、最后引用关闭的归还计数，以及账本满时的失败行为。

硬约束：
- 并发/原子：最后引用关闭与块归还位于同一原子操作，重复关闭只能有一次成功。
- 快照/恢复：快照往返后账本、句柄与计数器必须逐项一致。
- 确定性/顺序：同一 inode 重复删除只登记一次，重复打开不重复计块，重复操作得到同一账本状态。
- 上限/预算：账本项数、单文件块数与活动文件数分别封顶，超限失败关闭。

## 运行方式

```bash
go build ./...
go vet ./...
go test ./...
```
