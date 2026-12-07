# batch66-go-safety-vuln-05

模块路径：`gsb/batch66-go-safety-vuln-05`
包名：`task`
实现文件：`sql_statement_boundary.go`
用例目录：`tests/`

## 题面

解析只在全部检查通过后产出可绑定语句：顶层边界唯一、占位符与绑定值数量一致，失败不留可执行片段。

失败边界：一条本该只读的语句在执行前被拼成两条，字符串常量里的分号被当成边界，后半段绕过绑定；另一条语句里注释中的问号被算进占位符数量，绑定值整体错位；还有一条在解析失败后仍把前半段交给执行侧。权限判定与实际执行的内容因此不一致，审计也无法还原真正跑过什么。

实现位置：模块 `gsb/batch66-go-safety-vuln-05`，文件 `sql_statement_boundary.go`，包名 `task`，核心类型 `SqlStatementBoundary`。数据模型：Token 含 Kind、Text 与 Pos，Kind 取 identifier、number、string、quoted_ident、placeholder、punct；StatementInfo 含 Text、Tokens、Placeholders 与 CommentFree；BoundStatement 含 SQL 与 Args。对外接口保持不变：NewSqlStatementBoundary(cfg BoundaryConfig) *SqlStatementBoundary；Config() BoundaryConfig；Tokenize(sql string) ([]Token, error)；StripComments(sql string) (string, error)；Analyze(sql string) (StatementInfo, error)；PlaceholderCount(sql string) (int, error)；Bind(sql string, args []string) (BoundStatement, error)；Stats() BoundaryStats；ResetStats()；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① 长度上限按字节计，输入超过 MaxLength 返回 ErrStatementTooLong，不产出任何词法单元；非正表示不限制。
② 词法切分中，标识符由字母、数字与下划线组成，不以数字开头；数字为连续十进制；单引号内为字符串字面量；双引号内为引用标识符；问号为占位符；其余可见字符各自成为 punct；空白跳过但仍计入位置。
转换与判定：
③ 语句边界只在顶层识别：单引号与双引号内的分号属于字面量，不切分；出现两条及以上非空顶层语句返回 ErrMultipleStatements，整条输入拒绝，不返回任何语句。
④ 只允许一个可选的结尾分号，结尾分号不进入词法单元序列；输入为空、只有空白、只有注释或出现空语句时返回 ErrEmptyStatement。
⑤ 引号内转义按重复引号处理，两个连续单引号表示一个字面单引号，两个连续双引号表示一个字面双引号；未闭合的字符串返回 ErrUnterminatedString。
⑥ 注释剥离中，行注释从两个连字符到行尾，块注释从斜杠星号到星号斜杠；每个注释字符替换为一个空格，剥离后文本与原文等长，Pos 保持一致；未闭合的块注释返回 ErrUnterminatedComment。
⑦ 占位符只统计顶层引号之外的问号；注释内、字符串内与引用标识符内的问号不参与绑定；MaxPlaceholders 为正时超过返回 ErrPlaceholderBudget。
⑧ 词法单元数超过 MaxTokens 返回 ErrTokenBudget，且不返回部分词法单元。
⑨ Bind 要求 Args 数量与占位符数量完全相等，缺值或多值返回 ErrArgCountMismatch，不生成语句；相等时 SQL 为剥离注释、去掉结尾分号与首尾空白后的单条语句，Args 保持输入顺序。
终态、快照与统计：
⑩ PlaceholderCount 必须与 Analyze 对同一输入的占位符数量一致；两次 Analyze 同一输入得到相同文本、相同词法单元序列与相同位置。
⑪ 任一解析失败都不得返回可执行片段：Analyze 返回零值 StatementInfo，Tokenize 返回 nil，Stats 的 Rejected 只增加一次，Parsed 不增加；Bind 成功时 Bound 增加一。
⑫ 嵌套块注释不跟踪层级，遇到第一个星号斜杠即视为注释结束；占位符出现在注释内不计数；转义只认本模块支持的重复引号写法，其他方言不做兼容。Stats 与累计计数可随快照往返，空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有计数不变。

验收口径：需要给出两条顶层语句的拒绝结论、字符串与注释内问号的计数差异，以及绑定值数量不一致时是否产出语句。

硬约束：
- 并发/原子：解析失败不返回可执行片段，统计只在整次调用结束后记一次。
- 确定性/顺序：语句边界只在顶层识别，字面量与引用标识符内的分隔符一律无效。
- 上限/预算：语句长度、词法单元数与占位符数都有上限，超限立即失败。

## 运行方式

```bash
go test ./...
```
