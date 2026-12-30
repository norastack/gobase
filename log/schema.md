# 日志字段 v1

JSON 每条事件占一行。字段顺序无约束，不允许重复键。控制台格式仅用于人工阅读。固定样例见 [event-v1.json](testdata/event-v1.json)，测试单独校验动态时间。

| 字段 | 类型与单位 | 规则 |
| --- | --- | --- |
| `schema_version` | 整数 | 固定为 1，与模块版本独立 |
| `service` | 字符串 | 入口提供，必须非空 |
| `time` | UTC RFC3339Nano | 常规事件有值，显式零时间的 slog.Record 省略 |
| `level` | 字符串 | DEBUG、INFO、WARN、ERROR |
| `msg` | 字符串 | 短语，不拼接秘密。采样按级别和最终消息计数 |
| `logger`、`caller`、`stacktrace` | 字符串 | 可选，分别对应名称、源位置和堆栈。堆栈可能暴露路径 |
| `request_id`、`trace_id`、`span_id`、`trace_flags` | 字符串 | 配置提取器后由上下文独占。OTel 采用有效 Span 的十六进制标识 |
| `error_code`、`error_type` | 字符串 | 错误分类与 Go 类型。分类失败使用 unknown，不格式化原始错误 |
| `duration_ms` | 数值，毫秒 | Duration 统一转成浮点毫秒再分发，850 微秒对应 0.85。调用者传纯数值时自行遵守单位 |
| `rows_affected` | 整数 | GORM 已知行数，未知时省略 |
| 其他时间值 | UTC RFC3339Nano 字符串 | 业务时间字段在 JSON 和镜像中一致 |

系统保留 schema_version、service、time、level、msg、logger、caller、stacktrace。业务字段名最长 256 个 ASCII 字节，以字母开头。分组按点展开，作用域覆盖后续同组属性，包含 With 派生对象。非法命名空间中的后续字段丢弃，不提升到根层。敏感组的子字段继承脱敏规则。普通业务字段先绑定者优先，重复和无效键不写出。

镜像接收相同的已过滤业务字段。OTel 把时间、级别、正文、调用位置和 Logger 名称映射到原生记录或作用域。控制台和 OTel 不保证与 JSON 的文本布局相同。镜像失败计数只覆盖 Core 的同步写错误，异步后端由应用独立监控。

## 变更策略

可以增加不冲突的可选字段，接收端应容忍未识别字段。删除或重命名已承诺字段、修改类型或单位时先升级 schema，验证新旧查询与告警，再切换生产者，保留旧解析直到回退窗口结束。默认输出流、采样和脱敏变化也需明确发布说明。配置文件与输出格式分别校验。
