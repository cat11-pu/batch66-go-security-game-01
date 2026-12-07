# batch66-go-safety-vuln-10

模块路径：`gsb/batch66-go-safety-vuln-10`
包名：`task`
实现文件：`reproducible_build_normalizer.go`
用例目录：`tests/`

## 题面

条目路径、时间、属主与权限必须归一到登记规则，条目按相对路径原始字节序固定排序，产物摘要只由归一化后的条目决定；摘要与声明不一致时不产出可发布文件，并指出首个差异条目。

失败边界：同一份源码连续构建两次，审计记录出现两个不同产物摘要：一次是登记基准之外的时间戳被原样写进产物，另一次是条目路径带着构建根前缀和上级目录进入产物。摘要差异只来自输入环境，源码内容一致，却没有一步能指出差异从哪个条目开始；摘要比对失败时构建仍产出可发布文件。

实现位置：模块 `gsb/batch66-go-safety-vuln-10`，文件 `reproducible_build_normalizer.go`，包名 `task`，核心类型 `ReproducibleBuildNormalizer`，负责路径剥离、时间归一、属主与权限归一、确定性排序与摘要比对。对外接口保持不变：NewReproducibleBuildNormalizer(cfg NormalizeConfig) *ReproducibleBuildNormalizer；Config() NormalizeConfig；NormalizePath(path string) (string, error)；NormalizeTime(mtime int64) (int64, error)；NormalizeMode(mode uint32) (uint32, error)；NormalizeEntry(e Entry) (NormalizedEntry, error)；Normalize(entries []Entry) (NormalizeResult, error)；ArtifactDigest(entries []Entry) (string, error)；Check(entries []Entry, decl Declaration) (Mismatch, error)；Stats() NormalizeStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 条目路径必须位于构建根之下，去掉前缀后为非空相对路径；绝对路径、含上级段、空段或点段返回 ErrPathOutsideRoot。剥离只在构建根边界发生，前缀相同但边界不同的目录不视为根下内容。
② 同一相对路径出现两次返回 ErrDuplicatePath；条目数超过 MaxEntries 返回 ErrLimitExceeded；单条路径长度超过 MaxPathLength 返回 ErrPathTooLong。
转换与判定：
③ 条目时间戳与登记基准的偏移超过 MaxTimeSkew 返回 ErrTimeOutOfRange；范围内的值一律改写为登记基准，不保留原值。偏移按绝对值计算，早于与晚于基准使用同一允许范围。
④ 符号链接条目的时间戳与普通条目同样归一，不因条目类型跳过。
⑤ 空目录条目保留在结果中，大小记零，权限按登记集合处理。
⑥ 属主与属组统一改写为登记值，输入值不参与最终摘要。两者必须同时改写，任一输入值都不得进入产物摘要。
⑦ 权限位只保留登记集合内的位，其余清除；清除后没有任何允许位返回 ErrModeNotAllowed。登记集合为空时不保留权限位并直接返回错误。
⑧ 条目按相对路径原始字节序排序，不折叠大小写、不做本地化比较。比较使用路径原始字节，长短不同时按共同前缀后首个字节判定先后。
⑨ 同一输入重复归一化必须得到完全相同的条目序列与产物摘要，输入顺序不影响结果（确定性）。
⑩ 产物摘要为排序后规范化条目的 SHA-256；ArtifactDigest 与 Normalize 返回的摘要必须一致。
⑪ Check 按排序逐条比较声明摘要，返回首个不一致条目的路径、声明值与实际值；逐条一致后再比较签名保护的声明根摘要，不符返回 ErrDigestMismatch 且路径为空。声明缺少某个路径，或出现结果中不存在的路径，同样视为不一致。
终态、快照与统计：
⑫ 摘要比对通过前不产出可发布结果；快照保留配置、统计与最近一次成功摘要，畸形快照返回 ErrBadSnapshot 且现状不变。

验收口径：验收时要交回两次构建归一化后的条目序列与摘要差异、首个差异条目的定位结果，以及声明摘要不匹配时是否产出可发布文件。

硬约束：
- 确定性：同一输入重复归一化得到相同条目序列与摘要。
- 原子性：摘要比对通过前不产出可发布产物。
- 上限：条目数、单路径长度与时间戳偏移全部封顶。
- 顺序：排序与摘要必须与输入顺序、遍历顺序无关。非正上限表示不限制，但不得解释为跳过检查。

## 运行方式

```bash
go test ./...
```
