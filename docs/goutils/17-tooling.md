# 17 · 代码生成、版本比较、静态检查与文件头

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议把这些能力放在开发工具链。** gobase 的调用方不应因读取版本而引入分析器或构建系统。优先保留现成命令和仓库配置。

## 按任务选择

| 任务 | GoUtils 证据 | 新方案与验收 |
| --- | --- | --- |
| 生成目录 | `pkg/util/gen/gen.go:13` 的 OutDir 要求目录已存在，返回带末尾分隔符的路径 | 在各命令入口用 os.Stat、filepath.Join。区分缺失、非目录和权限错误。需要自动建目录时显式选择。比对输出树，避免字符串拼接依赖末尾分隔符 |
| 版本比较 | `pkg/util/version/version.go:75–114,184–186` 的 HighestSupportedVersion 对主版本有专门约束，Components 暴露可修改切片 | Go 模块标签优先用 [x/mod/semver](https://pkg.go.dev/golang.org/x/mod/semver) 校验后比较。先按产品规则过滤主版本和预发布，显式拒绝非法输入。精确发布格式沿用 [release.py](../../scripts/release.py)，运行程序版本见 [18](18-baseline.md) |
| lint、errcheck、shadow | `pkg/util/lint` 的 errcheck 与 shadow 依赖 bazel 构建条件，默认构建有占位文件 | 先核对已有 CI 检查与排除规则。只有确认独有误用和可维护的正反例时才在工具模块增加检查。按路径与原因审查豁免，不继承整份排除表 |
| hash、pass | hash 检查 Go 接口调用方式，pass 辅助遍历与处理注释。hash/testdata 仅是测试输入 | 若上游检查仍有缺口，先用分析器测试框架核对正确样例、误用样例、生成代码与局部豁免。确认与 Invar 等现有检查的职责边界 |
| 文件头 | `addlicense/main.go:87–97,426–430` 默认持有人 Google LLC、模板 apache。前 1,000 字节中的文字可以影响匹配 | 本仓 [LICENSE](../../LICENSE) 为 MIT。不能沿用命令默认值。默认只读，明确模板、持有人、年份、第三方文件和生成文件排除范围后才允许批量写入 |

## 复验与采用条件

- 旧版本函数对 v1.8.0 与 v2.0.0 选出 v1。修改返回的 Components 会改变原对象。OutDir 对现有目录补分隔符，对缺失目录报错。回归加入 v0、预发布、构建元数据、多个主版本、非法与空集合。
- 执行 `go test -mod=readonly -race -count=1 -tags=bazel ./pkg/util/lint/...`。errcheck 通过，其余四包没有对应测试。这次只切换 Go 构建标签，没有执行 Bazel。
- 以下只在临时目录写入。实测普通文件检查退出 1，含 copyright 字符串常量的文件退出 0，说明通过检查不足以证明文件头符合模板。显式指定模板连续写入两次，字节相同。尚未验证多文件并发检查的退出状态。

```bash
d=$(mktemp -d) || exit 1
go build -mod=readonly -o "$d/addlicense" ./addlicense || exit 1
printf 'package sample\n' > "$d/unlicensed.go"
printf 'package sample\nconst note = "copyright"\n' > "$d/word.go"
for file in "$d"/*.go; do
  status=0
  "$d/addlicense" --check "$file" || status=$?
  printf '%s exit=%s\n' "$file" "$status"
done
"$d/addlicense" -l mit -c Example -y 2026 "$d/unlicensed.go"
cp "$d/unlicensed.go" "$d/before"
"$d/addlicense" -l mit -c Example -y 2026 "$d/unlicensed.go"
cmp "$d/before" "$d/unlicensed.go"
```

如多个仓库需要统一规则，先在 CI 生成只读报告，比对漏报与误报。分别验证构建标签、脚本首行、已有第三方声明、重跑幂等及异常退出。回退只撤销新增检查或单独的文件头改动，不改变运行时依赖。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `dev_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/dev_test.go
```

```go
package spike

import (
	gen "github.com/LiangNing7/goutils/pkg/util/gen"
	version "github.com/LiangNing7/goutils/pkg/util/version"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestToolPolicy(t *testing.T) {
	got, err := version.HighestSupportedVersion([]string{"v1.8.0", "v2.0.0"})
	if err != nil || got.Major() != 1 {
		t.Fatal(got, err)
	}
	got.Components()[0] = 3
	if got.Major() != 3 {
		t.Fatal("expected original slice to be shared")
	}
	dir := t.TempDir()
	path, err := gen.OutDir(dir)
	if err != nil || path != filepath.Clean(dir)+string(os.PathSeparator) {
		t.Fatal(path, err, runtime.GOOS)
	}
	if _, err := gen.OutDir(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("accepted missing directory")
	}
}
```

</details>
