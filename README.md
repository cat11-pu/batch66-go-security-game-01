# batch66-go-safety-sys-01

- name: batch66-go-safety-sys-01
- 模块路径: gsb/batch66-go-safety-sys-01
- 包名: task
- 实现文件: mmap_cow_page_ledger.go
- 用例目录: tests/

## 题面

页级写时复制账本须在映射生命周期内保证共享页只在首次写入时复制一份私有副本、此后复用，并让页状态、私有页计数、预算、代际与统计在并发、失败和快照往返后自洽。

失败边界：旧实现把页状态与私有页计数分开维护，并发写同一共享页会各分副本并多加一次计数；COW 失败后留占位，重试再分配，预算被耗尽。msync 后私有脏页时而降级时而误放回共享态，快照恢复后代际与脏页集合对不上，旧句柄还能写已解除映射页。

实现位置：模块 `gsb/batch66-go-safety-sys-01`，文件 `mmap_cow_page_ledger.go`，包名 `task`，核心类型 `MmapCowPageLedger`。对外接口保持不变：`NewMmapCowPageLedger(cfg LedgerConfig) (*MmapCowPageLedger, error)`；`Map(name string, pageCount int) (*MappingHandle, error)`；`Write(h *MappingHandle, page int, data []byte) error`；`Read(h *MappingHandle, page int) ([]byte, PageState, error)`；`Msync(h *MappingHandle, pages []int) (int, error)`；`Munmap(h *MappingHandle) error`；`PageState(h *MappingHandle, page int) (PageState, error)`；`DirtyPages(h *MappingHandle) ([]int, error)`；`Snapshot() (LedgerSnapshot, error)`；`Restore(snap LedgerSnapshot) error`；`Stats() (LedgerStats, error)`；`Generation(name string) (uint64, error)`；`PrivatePageCount() (int, error)`；`MappingNames() ([]string, error)`；`SetPrivateBudget(limit int) error`；`MappingHandle.Name() (string, error)`；`MappingHandle.Generation() (uint64, error)`；`MappingHandle.PageCount() (int, error)`。

落地规则：
初始与登记：
① 配置校验：MaxPages 取 1 到 65536，MaxPrivatePages 非负，PageSize 取 16 到 1048576，越界返回 ErrInvalidConfig；合法配置下计数统计全零，预算等于 MaxPrivatePages。
② 映射登记：名称为空返回 ErrInvalidMapping，同名活动映射返回 ErrMappingExists，页数越界返回 ErrMappingPageLimit 且状态不变；成功后全部页共享态、零页内容。
③ 句柄校验：句柄记录名称、代际、页数与所属账本；空或外来句柄返回 ErrInvalidHandle；代际落后或映射已关闭返回 ErrStaleGeneration，读写、msync、查询先校验，页号越界返回 ErrInvalidPage。
转换与判定：
④ 写共享页：校验页号与载荷，越界返回 ErrInvalidPage，空载荷或超长返回 ErrInvalidPayload；通过后在预算内分配私有副本，零页为底写入并转私有脏，计数与 COW 次数各加一。
⑤ COW 失败：预算不足返回 ErrPrivateBudgetExceeded，不留占位，页状态、计数与统计不变；SetPrivateBudget 低于当前计数或为负返回 ErrInvalidBudget；提高预算后重试须完整 COW，成功只加一份私有页，失败不计分配。
⑥ 写私有页：私有页直接复用副本，零页为底覆盖载荷并转私有脏，不新增私有页与 COW 次数；同一写序列得到同一状态与统计。
⑦ msync：先整体校验，空列表或越界返回 ErrInvalidPage 且一页不清；通过后只把私有脏页降为私有干净，保留副本与计数，共享页不动，返回清脏页数。
⑧ 并发写：同一共享页的并发写由账本串行化，只允许一次 COW 成功，其余复用副本并覆盖载荷；私有页计数只加一，成功写次数等于统计。
终态、快照与统计：
⑨ munmap：解除活动映射时释放私有页、递减计数并记释放数；已发放代际不变，同名再登记取得旧代际加一的新代际；旧代际句柄的读写、msync、查询与重复解除均返回 ErrStaleGeneration。
⑩ 快照与恢复：快照含配置、预算、私有页计数、统计及每个映射（含已关闭）的代际、页状态、内容与关闭标记，映射按名升序；恢复先校验 MaxPages 与 PageSize，不一致返回 ErrInvalidSnapshot，成功后逐项还原。
⑪ 查询与统计：PageState 与 DirtyPages 返回只读结果，脏页按页号升序且只列私有脏页；MappingNames 只列活动映射并按名升序；Generation 返回最新已发放代际，未登记返回零；仅成功操作累计统计。
验收口径：两个并发写同一共享页只产生一份私有副本且私有计数只加一；快照恢复后脏页集合、代际、预算与统计一致；失败路径不改变状态与计数。
硬约束：
- 并发/原子：状态变更在同一互斥区完成，同一共享页只发生一次 COW，失败的 COW 不改变状态与预算占用。
- 快照/恢复：页状态、脏位、代际、计数、预算与统计往返一致，切片深拷贝隔离。
- 确定性/顺序：同一写序列得到同一页状态、升序脏页集合与同一统计，不依赖遍历顺序。
- 上限/预算：单映射页数与私有页总数封顶，超限失败关闭。

## 运行方式

```bash
go test ./...
```
