# Security policy · 安全报告

**Do not post credentials, personal information or sensitive reproductions in public issues, PRs, logs or test fixtures.** Please use [private reporting](https://github.com/norastack/gobase/security/advisories/new) when available. If unavailable, ask [the maintainer](https://github.com/LiangNing7) or your NoraStack organization owner for a private channel before sharing details.

## 支持范围

| 版本 | 维护方式 |
| --- | --- |
| main 与最新正式版，目前为 v0.2.x | 维护人分诊、安排回归和修复。安全补丁通过新标签交付 |
| 测试分支与预发布包 | 接收问题并在开发分支修复。接口仍可能调整 |
| v0.1.x 与更早版本 | 建议升级至最新正式版。没有单独维护的补丁分支 |

## 私密报告与响应

1. 优先使用[私密报告入口](https://github.com/norastack/gobase/security/advisories/new)。公开仓库的功能说明见 [GitHub 私密报告指南](https://docs.github.com/en/code-security/how-tos/report-and-fix-vulnerabilities/report-privately)。若当前账户看不到入口，组织成员通过内部渠道联系维护人 [@LiangNing7](https://github.com/LiangNing7)。外部人员只先请求私密渠道，确认前不要披露细节。
2. 用合成输入提供模块和 Go 版本、使用的适配器、最小复现、预期与实际结果、影响和可用的临时规避方式。只提供必要信息。
3. 当前维护人负责确认收到、分级、协调补丁和披露时间。建议目标为 3 个工作日内确认、7 个工作日内给出初步评估。遇到直接影响用户的高优先级报告应优先协调缓解措施。时间目标待维护团队确认，不构成修复时限保证。
4. 修复后由独立审查人复核，提供受影响版本、建议升级版本与回退办法，按约定时间发布公告。发布前运行 `govulncheck -show verbose ./...`。消费方要按自己的依赖和调用路径重新扫描。

结构化日志过滤无法识别所有自由文本。自定义 Hook、提取器、导出器和 LogValuer 应来自可信代码。若发生泄漏，先限制访问、轮换凭据、检查下游留存与副本。单独回退版本无法清除已经写出的数据。
