# authz · 按域授权与策略刷新

[可执行示例](authz_test.go) 使用编辑者和只读角色的典型规则。运行 `go test -run Example ./authz`。接口适合 API 对资源读写的决策，也适合作业执行前按已提交版本重新校验权限。入口注入 Evaluator，只有 `err == nil && decision.Allowed` 时继续。

## 规则

主体来自认证层，命名空间和类型来自已解析的可信资源。主体、角色及命名空间按完整字符串、区分大小写匹配。拒绝请求中的星号、空主体、空命名空间、空类型和空动作。空 Name 表示集合，单对象操作必须由入口确认 Name 已提供。

- Binding 在一个命名空间中将主体关联到角色。规则只能指向一个主体或一个角色，同名主体无法自动获得角色。
- 只有 Kind、Name、Action 允许完整字段 `*`。Name 的星号也包括集合。多个匹配规则以 Deny 优先，未命中拒绝。Reason 为 allow、deny 或 no_match，错误时决策为零值。
- `New(Policy)` 和 `Engine.Update` 校验并复制完整策略。Version 使用递增的非零 uint64。并发发布时旧版本不能覆盖新版本，错误保留上次快照。空规则可显式撤销全部权限。持久化、并发事务、审计与历史模型转换由产品管理。

## 从存储刷新

`NewRefresher(RefreshConfig)` 要求 Load、Interval、Timeout、MaxAge。前两项时间均为正且各自小于 MaxAge，建议为加载耗时和调度延迟预留余量。Load 必须读取可信完整快照、响应上下文取消。Timeout 包含加载、编译与版本核对，发布前检查实际期限，即使定时器尚未通知也拒绝迟到的快照。同一版本必须保持内容和顺序一致。

1. Start 同步加载成功后才启动单一刷新任务。传入服务整个运行期的上下文。实例只启动一次，首次失败需重新构建。
2. Status 提供 Ready、Version、LastSuccess、Failures 和脱敏 LastError。刷新失败保留旧快照，默认停止授权。显式开启 AllowStaleOnError 可在 MaxAge 内继续读取。窗口从最后一次成功加载的开始时刻计时，超期一律拒绝。对即时撤权使用 `DecideAtLeast(ctx, request, committedVersion)`，最低版本从可信事务获取，无法证明时由入口拒绝。
3. 停止接单后 Stop 取消并等待任务，超时可再次等待。取消运行上下文或 Stop 后立即失去就绪。等加载器退出再释放存储。该包不会关闭借入资源。
