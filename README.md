# batch66-go-safety-auth-17

模块路径：`gsb/batch66-go-safety-auth-17`
包名：`task`
实现文件：`sigv4_scope_binder.go`
用例目录：`tests/`

## 题面

云请求的验签必须同时绑定签名头集合、区域服务作用域与负载摘要，任一项缺失或额外加入都失败关闭，临时凭据只能收窄。

失败边界：云请求的签名校验放过了越界调用：访问密钥只登记了某个区域和某个服务，请求改报另一服务后被接受；签名头被增删后验签仍然通过；请求体被替换但沿用旧摘要也没有被发现。

实现位置：模块 `gsb/batch66-go-safety-auth-17`，文件 `sigv4_scope_binder.go`，包名 `task`，核心类型 `Sigv4ScopeBinder`。对外接口保持不变：`NewSigv4ScopeBinder(cfg ScopeConfig) *Sigv4ScopeBinder`；`Config() ScopeConfig`；`SetNow(now time.Time)`；`RegisterKey(key AccessKey) error`；`RevokeKey(keyID string) error`；`RegisterToken(token SessionToken) error`；`LookupKey(keyID string) (AccessKey, bool)`；`PayloadDigest(body []byte) string`；`Verify(req SignedRequest) (ScopeVerdict, error)`；`Stats() ScopeStats`；`Snapshot() ([]byte, error)`；`Restore(data []byte) error`。

落地规则：
初始与登记：
① 访问密钥登记时必须给出密钥标识、非空区域列表、非空服务列表与非空签名头列表；签名头名统一小写且不得为空；有效期的结束不得早于开始；重复密钥标识返回 ErrKeyExists。
② 临时凭据的区域与服务只能是密钥范围的子集；登记时试图扩大返回 ErrTokenScopeWiden；令牌列表为空表示继承密钥范围，非空时与密钥范围取交后生效；令牌到期时刻晚于密钥有效期同样返回 ErrTokenScopeWiden。
转换与判定：
③ 密钥登记过的区域与服务才是允许范围；请求声明的区域或服务不在范围时分别返回 ErrRegionOutOfScope 与 ErrServiceOutOfScope，请求头里的同名值不得扩大范围。
④ 签名头集合必须与密钥登记集合完全一致；缺失、额外加入或大小写归一后仍不等都返回 ErrSignedHeadersMismatch；已签名头出现空值同样视为不一致。
⑤ 同名签名头在请求里多次出现时先按 HTTP 规则合并为一个值再比对，合并不得改变头集；签名头列表中的重复项先去重。
⑥ 负载摘要必须是小写十六进制，且必须覆盖完整请求体；请求体被替换而摘要未变返回 ErrPayloadDigestMismatch；空请求体必须使用空体的真实摘要，缺省摘要与空体摘要不能互换；缺省摘要返回 ErrInvalidRequest。
⑦ 请求日期必须落在密钥有效期内，并在 MaxClockSkew 允许的偏移内；超出分别返回 ErrKeyWindow 与 ErrClockSkew；MaxClockSkew 非正时不做偏移检查。
⑧ 作用域日期必须等于请求日期的 UTC 日期，即使日期仍在偏移内，作用域日期不同也返回 ErrScopeDateMismatch。
⑨ 临时凭据必须绑定到已登记且未撤销的密钥；令牌未知返回 ErrTokenNotFound，过期返回 ErrTokenExpired。
⑩ 签名标记无效返回 ErrSignatureInvalid；访问密钥未知或已撤销分别返回 ErrKeyNotFound 与 ErrKeyRevoked，撤销必须幂等。
⑪ 任一项通过都不代表整体通过：只有签名、密钥、时段、作用域日期、区域、服务、令牌、签名头与摘要全部通过才返回判定结果；重复提交同一合法请求按无状态验签处理，不建立消费记录。
终态、快照与统计：
⑫ 快照必须保留密钥、令牌、撤销标记与统计；恢复后撤销仍生效，令牌作用域仍按原值收窄；空载荷或无法识别的载荷返回 ErrBadSnapshot 且现有内容不变。

验收口径：验收时需要给出服务被改成同区域另一服务时的拒绝结果、请求体替换但保留原摘要时的判定，以及并发验签的接受计数。

硬约束：
- 头集/作用域/摘要：签名头集合、区域服务作用域与负载摘要必须同时绑定，任何一项缺失或额外加入都失败关闭。
- 并发/原子：同一密钥的验签计数必须原子更新，并发验签不得互相覆盖。
- 快照/恢复：撤销标记、令牌与作用域必须随快照往返，恢复后不得复活已撤销密钥。
- 上限/预算：临时凭据只能收窄、不能扩大。

## 运行方式

```bash
go test ./...
```
