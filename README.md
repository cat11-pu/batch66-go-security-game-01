# batch66-go-safety-net-08

模块路径：`gsb/batch66-go-safety-net-08`
包名：`task`
实现文件：`doh_message_binding.go`
用例目录：`tests/`

## 题面

请求以方法、路径、媒体类型、消息标识与查询内容组成绑定，只接受登记组合；解码、缓存键与应答校验都围绕同一绑定，任何不符即拒绝，不得先解码后判定。

失败边界：一个 DNS over HTTPS 入口同时接受 GET 与 POST，但只登记 POST 的路径也被 GET 访问成功；媒体类型声明与实际载荷不一致仍被解码；应答状态码是 302 时，调用方跟随到另一端点；同一缓存键先后对应两份不同查询内容，缓存返回错误答案。证书与端点都正确，问题出在请求与应答的绑定环节，只接受登记媒体类型组合正是入口既定防护策略。

实现位置：模块 `gsb/batch66-go-safety-net-08`，文件 `doh_message_binding.go`，包名 `task`，核心类型 `DohMessageBinding`。对外接口保持不变：NewDohMessageBinding(cfg BindingConfig) *DohMessageBinding；Config() BindingConfig；RegisterEndpoint(path, method, mediaType string) error；DecodeGetParam(param string) ([]byte, error)；CacheKeyFor(req Request) (string, error)；Bind(req Request) (BoundRequest, error)；Lookup(cacheKey string) (BoundRequest, bool)；VerifyResponse(bound BoundRequest, resp Response) error；Stats() BindingStats；Snapshot() ([]byte, error)；Restore(data []byte) error。

落地规则：
初始与登记：
① RegisterEndpoint 只接受斜杠开头路径、GET 或 POST 方法、application/dns-message 媒体类型；非法输入返回 ErrInvalidEndpoint，重复登记同一组合返回 ErrEndpointExists。
转换与判定：
② Bind 先按路径、再按方法、最后按媒体类型查找；路径未登记返回 ErrEndpointNotFound，方法未登记返回 ErrMethodDenied，媒体类型不匹配返回 ErrMediaType。
③ GET 必须带且只带一个 dns 参数，按无填充 base64url 解码；缺少参数、多个参数或解码失败返回 ErrInvalidQuery；带填充字符的输入不得接受；GET 携带请求体同样返回 ErrInvalidQuery。
④ POST 只用请求体且不得带查询参数；请求体为空返回 ErrInvalidQuery，超过 MaxBodyBytes 或 MaxMessageBytes 返回 ErrBodyTooLarge；POST 带查询参数返回 ErrInvalidQuery。
⑤ 解码后的消息至少包含十二字节头部，问题数必须为一；消息标识取前两字节大端值，必须等于请求声明的 MessageID，否则返回 ErrIDMismatch，服务端不得改写标识。
⑥ 问题名从第十三字节起按长度前缀解析，每个分段以长度字节开头，终止于零长度分段，随后两字节为查询类型、两字节为类别；类别不是 1、分段长度非法或名称截断都返回 ErrInvalidQuery。
⑦ 缓存键由方法、路径、消息标识、问题名与查询类型确定；同一请求重复派生得相同键，标识或问题名不同得不同键。
⑧ 请求自带缓存键时必须与派生键一致，否则返回 ErrCacheKeyMismatch 且不写入缓存；同一键已绑定不同请求指纹时不得覆盖原绑定。
⑨ VerifyResponse 只接受状态码 200；任何 3xx 返回 ErrRedirectDenied 且不得跟随 Location；其他状态码返回 ErrUnexpectedStatus。
⑩ 应答媒体类型必须与绑定请求一致，否则返回 ErrMediaType；内容编码只接受空值或 identity，其他编码返回 ErrEncodingMismatch，不得按压缩内容解析。
⑪ 应答体的消息标识必须等于绑定标识，问题名与查询类型必须与绑定一致，否则返回 ErrIDMismatch 与 ErrQuestionMismatch；应答体超过 MaxMessageBytes 返回 ErrBodyTooLarge。
终态、快照与统计：
⑫ Stats 返回登记端点数、成功绑定数、缓存数与拒绝数；快照保留端点、缓存绑定与计数，Restore 拒绝空载荷或无法识别的载荷并返回 ErrBadSnapshot，失败时现有缓存不变。

验收口径：验收核对非登记媒体类型被拒绝时的错误、302 不跟随的结论，以及同一请求两次派生缓存键与两次绑定的键值比对结果。

硬约束：
- 并发/原子：方法与媒体类型须在解码前绑定，未登记组合一律失败关闭，不得先解码后判断。
- 确定性/失败关闭：消息标识由请求声明并贯穿绑定、缓存键与应答校验，服务端不得改写；重定向都必须拒绝，不得引到未登记端点。
- 上限/预算：请求体、消息体与应答体都受登记上限约束，超限即拒绝。
- 快照/恢复：端点、缓存绑定与计数必须随快照往返，恢复后同一请求必须得到相同缓存键。

## 运行方式

```bash
go test ./...
```
