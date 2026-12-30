# 15 · 小文件的原子替换

> 初次调研以 v0.2.0 为基线。后续范围见[实现设计](implementation.md)，当前代码与验收见[评审入口](README.md)。

**建议优先验证 `gobase/atomicfile`。** 这是扫描旧 pkg/util/file 后发现的跨仓重复实现。目标是把一份小文件完整交给读取方。目录权限、文件格式和发生冲突时谁能覆盖，继续由调用者决定。

## 消费依据

| 当前实现 | 已有行为 | 必须保留 |
| --- | --- | --- |
| Nora `internal/cli/config/config.go:474–511` | 创建目录并调整权限，同目录临时文件，写入、Sync、关闭后 Rename | 产品继续管理目录。新文件访问权限、失败清理和同步要求不能放松 |
| Invar `internal/invar/compiler/dependencies.go:426–446` | 相同内容跳过写入，临时文件成功关闭后替换 | 不改内容时不改变时间戳。是否跳过必须由调用者决定 |
| Nora `internal/context/knowledge/objectstore.go:48–67` | 另有类似落盘步骤 | 可做第二批验证。大型文件、数据库压缩与同一目录多文件提交不自动纳入 |

GoUtils `pkg/util/file/file.go:164–199` 的 SafeMove 对重命名错误回退为复制，复制直接创建目标，且向标准输出写诊断。`WriteFile` 直接写最终路径。两者不能提供上表共同要求的“替换前失败，读者仍看到旧内容”。

## 接口提案

```text
func Replace(path string, data []byte, perm fs.FileMode) error
```

首版仅面向受控本地目录、普通小文件和支持原子替换的目标文件系统。使用标准库。目录存在且调用方已验证位置及访问权限，不自动创建或修改父目录。不能承诺跨平台或跨文件系统具备相同语义，尤其要检查 [os.Rename 的平台限制](https://pkg.go.dev/os#Rename)。

1. 在目标目录创建独占临时文件，初始权限限制为仅所有者可读写。拒绝特殊模式位。调用方限制最终权限，Nora 配置使用 0600（config.go:315），Invar 缓存使用 0444（dependencies.go:423）。分别验收两种最终模式。写入全部内容后再应用目标权限和 Sync。
2. 任何短写、写入、权限或同步错误都不得执行替换。收集关闭与清理错误，保留主因。禁止在失败时改用直接覆盖。只有成功关闭后才执行一次 Rename。
3. Rename 成功是内容对读取方可见的提交点。只承诺可见性，断电后目录项持久性需另行验证。若后续支持目录同步，必须能报告“已经替换但同步失败”，禁止盲目重试。调用方持有多写者仲裁与序列化责任。
4. 不接受调用者不信任的任意路径。需要处理受限目录时单独评估基于 os.Root 的路径约束和链接策略。未完成平台验证前保留原实现。

## 不随本包迁移的能力

- 文件类型、ZIP 内容检查、HTTP 缓存头归上传或下载策略。旧 `IsZipFileUncompressed` 只检查第一个非目录条目，不能作为整包判断。
- 目录判断、Touch、创建、枚举、路径分片、父路径和正则过滤优先使用 os、filepath。旧 ListDir 失败后可能列出父目录。删除或清空目录不提供宽泛的公共封装。
- 代码生成输出目录见[17](17-tooling.md)，配置监听见 [app.Reload](../../app/reload.md)。两者只关心成功提交的目标，不监听临时文件内容。

## 验收与回退

本地种子实验故意进行部分写入后返回错误，旧文件内容不变且无孤立临时文件，随后成功替换。也确认了 ListDir 对缺失目录回退到父目录的行为。模型没有实现全部权限及清理错误处理，不能据此承诺崩溃持久性。

试点依次验证已有文件、首次创建、相同内容、失败注入、并发读取无半行以及与 Reload 的实测联动。新旧函数交替写入同一测试目录但每次只允许一个写者。回退切回原函数，路径、权限及内容格式保持原样。

<details>
<summary>展开独立实验与复跑方法</summary>

将代码块另存至仓库外的临时目录，命名为 `files_test.go`。在 GoUtils 根目录执行，文件路径替换为实际路径。Go 1.27.5，Linux amd64。测试断言包含旧行为，旧实现改变后应审查预期。

```bash
go test -mod=readonly -race -count=1 -timeout=10s /tmp/files_test.go
```

```go
package spike

import (
	"errors"
	f "github.com/LiangNing7/goutils/pkg/util/file"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func publish(path string, write func(io.Writer) error) error {
	file, err := os.CreateTemp(filepath.Dir(path), ".pending-*")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	err = write(file)
	if err == nil {
		err = file.Sync()
	}
	if err = errors.Join(err, file.Close()); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}
func TestPublish(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "settings")
	if err := os.WriteFile(path, []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	fail := errors.New("interrupted")
	err := publish(path, func(w io.Writer) error { _, _ = io.WriteString(w, "partial"); return fail })
	b, _ := os.ReadFile(path)
	names, _ := os.ReadDir(dir)
	if !errors.Is(err, fail) || string(b) != "old" || len(names) != 1 {
		t.Fatal(err, string(b), names)
	}
	err = publish(path, func(w io.Writer) error { _, e := io.Copy(w, strings.NewReader("new")); return e })
	b, _ = os.ReadFile(path)
	if err != nil || string(b) != "new" {
		t.Fatal(err, string(b))
	}
	if err = os.Mkdir(filepath.Join(dir, "sibling"), 0700); err != nil {
		t.Fatal(err)
	}
	if len(f.ListDir(filepath.Join(dir, "missing"))) != 1 {
		t.Fatal("unexpected old parent fallback")
	}
}
```

</details>
