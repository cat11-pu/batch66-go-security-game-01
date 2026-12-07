# batch66-go-safety-sys-03

模块路径：`gsb/batch66-go-safety-sys-03`
包名：`task`
实现文件：`casefold_name_arbiter.go`
用例目录：`tests/`

## 题面

折叠目录内一个折叠键只对应一个条目，登记时的原始拼写始终是对外名字；折叠只作用于声明它的那一个目录，不被子目录继承；超长折叠键与超量条目一律拒绝，不留部分索引。

失败边界：折叠目录创建同名文件时按忽略大小写判定重复，却把新写法覆盖到原条目上，原始拼写随之丢失；两个只差大小写的创建请求同时到达都报告成功，目录里出现两个折叠键相同的条目；子目录还继承父目录的折叠行为，本应区分大小写的子目录也开始误判。

实现位置：模块 `gsb/batch66-go-safety-sys-03`，文件 `casefold_name_arbiter.go`，包名 `task`，核心类型 `CasefoldNameArbiter`。对外接口保持不变：NewCasefoldNameArbiter(cfg CasefoldConfig) *CasefoldNameArbiter；Config() CasefoldConfig；CreateDirectory(parentID string, spec DirectorySpec) (DirectoryInfo, error)；CreateFile(dirID, name string) (NameEntry, error)；Lookup(dirID, name string) (NameEntry, bool, error)；List(dirID string) ([]NameEntry, error)；Rename(dirID, oldName, newName string) (NameEntry, error)；Delete(dirID, name string) (NameEntry, error)；Directory(dirID string) (DirectoryInfo, bool)；Stats() CasefoldStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 名字不能为空、不能包含路径分隔符；折叠键按目录自己的标志计算，非折叠目录用原名，折叠目录用小写；折叠键字节数超过 MaxFoldKeyBytes 返回 ErrNameTooLong，其余非法名字返回 ErrInvalidName。
② 根目录标识固定为 root 且不折叠；创建子目录必须给出唯一标识、非空名字与折叠标志，父目录不存在返回 ErrDirNotFound，目录标识重复返回 ErrDirExists。
转换与判定：
③ 非折叠目录按原始拼写精确匹配；折叠目录查找忽略大小写，返回登记时的原始拼写，不返回调用方写法。
④ 创建时折叠键已被占用返回 ErrNameConflict，不覆盖既有条目；既有条目的原始名、折叠键与类型都不变。
⑤ 仅大小写不同的改名视为与自身冲突，接受，但原始名保持登记时的写法不变，折叠键也不变。
⑥ 改名为另一个折叠键时更新原始名；目标折叠键属于其他条目返回 ErrNameConflict，两者不变。
⑦ 折叠只作用于声明折叠的那一个目录，不被子目录继承；每个子目录按自己的折叠标志裁决条目，父目录的折叠不影响子目录内容。
⑧ 点段在折叠键计算之前就被拒绝，折叠过程不得把点段变成合法名字。
终态、快照与统计：
⑨ List 按折叠键字节序返回条目，携带原始名、折叠键与子目录标识；单目录条目数超过 MaxEntriesPerDir 返回 ErrEntryBudget，不登记；Stats 返回目录数、文件数、条目数与折叠目录数，条目数不含根目录。
⑩ 删除按折叠键定位并返回原始名；不存在返回 ErrNameNotFound；非空目录不允许删除，返回 ErrDirNotEmpty。
⑪ 折叠键相同而原始名不同的两个条目在删除时只按折叠键命中唯一条目，返回的永远是登记时的原始名，调用方写法只用于定位。
⑫ 目录自身被改名只改变父目录中的条目名，目录标识、折叠标志与内部折叠键全部继续有效。

验收口径：验收需给出折叠与非折叠目录对同一名字的查找差异、仅大小写改名后的原始名，以及并发创建同一折叠键的成功计数。

硬约束：
- 唯一/原子：同一折叠键在目录内只能对应一个条目，占用检查与条目登记必须同一临界区完成，并发创建同键名字只能有一个成功。
- 上限/预算：单目录条目数与折叠键字节数同时封顶，超限请求不得留下条目或部分索引。
- 快照/恢复：快照保存目录树、折叠标志、原始名与条目顺序，恢复后的查找与列表结论不变，Restore 拒绝空载荷或非法载荷并返回 ErrBadSnapshot，现有状态不变。
- 确定性：列表顺序只由折叠键决定，同一组条目在任何顺序下都得到相同顺序。

## 运行方式

```bash
go test ./...
```
