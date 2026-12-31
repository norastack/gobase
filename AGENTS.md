# gobase 开发约定

- 修改前阅读 [参与指南](CONTRIBUTING.md) 和 [包稳定性表](docs/stability.md)。通过 `invar arch map <目录>`、`invar codemap <符号或路径>` 检查依赖、复用点及调用方。开发时只读已保存的地图。
- 本库的规则放在 `.invar/`。新增公开包同步更新架构清单、稳定性表和独立安装测试。基础包不引入产品或控制面，SDK 适配留在专用包。调用方持有策略，资源移交、取消、失败清理和并发关闭必须有测试。
- 面向消费者的资产只放在 `invar/`。修改清单、模板或相关运行时后执行 `python3 -B scripts/check_invar.py`。不得自动改动消费仓库。
- 用 `invar guard --pre-write <路径>` 检查新增目录，修改后执行 `invar verify --profile task`。测试通过且地图输入变化后，按 [invar-code-map](.agents/skills/invar-code-map/SKILL.md) 更新一次地图，在当前会话核对并完成待处理的业务说明。最后运行 `invar codemap check` 和 `invar codemap semantics check`。CI 和只读评审只检查。保留人工说明，不手改生成物。
