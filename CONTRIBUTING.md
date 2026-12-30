# 参与 gobase

维护人 [@LiangNing7](https://github.com/LiangNing7) 负责公共接口、依赖升级和发布。请说明真实使用场景、期望行为、失败反例和回退办法。敏感问题走[私密报告流程](SECURITY.md)。

## 提交前检查

使用受支持的 Go 最新补丁版，关闭外部工作区。完整测试需要 CGO 和 C 编译器。版本工具使用 Python 3.10 以上。

```bash
export GOWORK=off
go mod tidy -diff
go mod verify
go vet ./...
go test -mod=readonly -race -count=1 -cover ./...
CGO_ENABLED=0 go test -mod=readonly ./...
go test -run '^$' -fuzz '^FuzzJSONInput$' -fuzztime=10s ./app
go test -run '^$' -fuzz '^FuzzWindow$' -fuzztime=10s ./pagination
go test -run '^$' -fuzz '^FuzzReverse$' -fuzztime=10s ./stringsx
go test -run '^$' -fuzz '^FuzzConfig$' -fuzztime=10s ./log
go test -run '^$' -fuzz '^FuzzNamespace$' -fuzztime=10s ./log
go test -run '^$' -bench . -benchmem -count=3 -benchtime=300ms ./log
python3 -B -m unittest discover -s scripts
```

在干净提交上运行 `python3 -B scripts/consumer.py v0.0.0` 验证独立安装。新增包时把对应依赖边界写进消费者脚本。需要真实后端时，在本机 Docker 环境执行 `python3 -B scripts/integration.py`。该脚本自行创建和回收七个临时实例，详见[验收方法](docs/goutils/verification.md)。

- 用独立分支和小提交，每次变更附失败用例与修复后的结果。提交主题采用 `type(scope): summary`，范围可省略。用 `fix` 表示修复、`feat` 表示新功能、`docs` 表示文档、`test` 表示测试，破坏性变更使用 `!` 或正文中的 `BREAKING CHANGE:`。
- 公共接口、Go 版本、字段含义或采样规则发生变化时，更新[兼容约定](docs/compatibility.md)、[日志字段](log/schema.md)、示例和 [CHANGELOG](CHANGELOG.md)。升级依赖时对比真实消费程序的 go.mod 和二进制模块清单。
- CI 用 apidiff 检查公开 API，重放固定样例，运行 SQLite、OTel 内存 Recorder、竞态、模糊测试和独立消费程序。基准产物随 CI 保存。比较同一工具链与机器的中位数和分配次数，不用跨机器的绝对耗时作硬门槛。
- 新功能请给出至少两个可复用场景或独立的公共价值说明。框架适配留在子包。测试和文档只使用合成数据。
