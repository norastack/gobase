# httpclient · 限定源站的静态请求头

[可执行示例与重定向测试](headers_test.go) 使用内存传输及回环 HTTP。运行 `go test -race ./httpclient`。

`WithHeaders(next, origin, headers)` 构造 http.RoundTripper。origin 必须为明确的 HTTP 或 HTTPS 源站，包含协议、主机和可选端口。禁止凭据、路径、查询参数和片段。每次发送都核对目标源站与自定义 Host，跨域或协议变化直接返回 ErrOrigin，不向目标发包。默认端口和显式相同端口等价。IPv6 字面量按地址值比较，前导零及压缩形式不影响同源判断。重定向次数、总体超时及底层 TLS 策略仍由 http.Client 和委托传输控制。

允许 X-Client、X-Request-Id、Kubectl-Command 和 Kubectl-Session。每个头仅接受一个不超过 128 位的标识，首位字母或数字，后续可用字母、数字、点、斜线、下划线和连字符。只填受控标识，不传原始命令参数、认证头、Cookie 或完整 URL。稳定的命令 ID 见 [cli](../cli/README.md)。如需每次请求的不同 ID，应在创建请求时设置，已有值优先。

构造时复制配置。每次 RoundTrip 使用原上下文复制请求和 Header。Body 保持标准库的共享语义，装饰器不读取请求体，被拒绝的请求会关闭 Body。委托传输必须支持并发。仅对专属客户端使用，不修改全局默认传输。
