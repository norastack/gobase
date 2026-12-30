# netx · 地址和可信代理

[执行示例和反例测试](netx_test.go) 可用 `go test -race ./netx` 运行。适用于监听配置校验、目标端口补全和受控网关后的地址记录。仅检查语法，不查询本机地址或 DNS。

- `DialAddress(value, defaultPort)` 接受裸 IP、ASCII DNS 名或显式主机端口。保留已有端口。裸 IPv6 视为完整 IP，附带端口须加方括号。默认端口为 0 时必须显式提供端口。拒绝空目标、未指定 IP、区域标识和无效端口。域名合法不能替代目的地访问控制。
- `ListenAddress(value)` 要求显式端口，允许 :0 与 [::]:0。空主机可能监听所有网卡，对外范围由部署配置决定。仅本地服务请明确选择回环地址。
- `Peer(r.RemoteAddr)` 仅解析连接 IP 和端口，保留真实地址族。直连校验应使用此方法。零值 Proxies 不信任任何代理。
- `NewProxies(prefixes, maxHops)` 要求明确的规范网络前缀及 1 到 64 的链长度限制。ClientIP 仅在对端命中可信网段时读取 X-Forwarded-For，按等价于从右向左跳过可信代理的规则取最靠右的不可信地址。仅匹配网段时将 IPv4 映射地址还原。重复、缺失、全可信、超长或格式有误的链返回错误，调用者必须保留未知状态。

仅在入口网关明确重写或追加实际源地址且链路受控时开启。转发头不能证明用户身份。有关部署约束见 [MDN 的 X-Forwarded-For 说明](https://developer.mozilla.org/en-US/docs/Web/HTTP/Reference/Headers/X-Forwarded-For#security_and_privacy_concerns)。
