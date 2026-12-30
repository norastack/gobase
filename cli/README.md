# cli · Cobra 输入输出和命令标识

[可执行示例](cli_test.go) 用内存流运行完整命令，执行 `go test -race ./cli`。该包可用于可测试 CLI、脚本的结构化输出和请求来源标记。

- 在命令执行前调用 `Streams{In: input, Out: output, Err: diagnostics}.Apply(root)`。三条流必须明确提供。子命令通过 InOrStdin、OutOrStdout、ErrOrStderr 继承，机器输出与诊断分开。调用者持有流，禁止并发修改同一命令。
- 用 `NewCommands(map[*cobra.Command]string{show: "resource.show"})` 建立白名单。运行回调通过 ID(cmd) 按命令对象取稳定标识，未登记命令直接返回 ErrCommand。命令 ID 为首位英文字母、最长 64 位的英文字母、数字、点、连字符和下划线组合，必须唯一。配置复制后可并发查询。
- 仅将已审核的命令 ID 传给 [httpclient](../httpclient/README.md)。不要从原始参数、文件名、环境变量或 URL 生成请求头。会话与请求 ID 由调用者使用 [id](../id/README.md) 按需分配。
