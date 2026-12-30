package log_test

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
)

func BenchmarkRoutes(b *testing.B) {
	for _, mode := range []string{"bound", "per-call", "slog", "redaction", "caller", "sampled", "parallel", "file"} {
		b.Run(mode, func(b *testing.B) {
			cfg := log.Config{Service: "api", Output: io.Discard, ContextFields: map[string]func(context.Context) string{
				"request_id": func(context.Context) string { return "r1" },
			}}
			switch mode {
			case "caller":
				cfg.AddCaller = true
			case "sampled":
				cfg.Sampling = &log.SamplingConfig{Tick: time.Hour, Initial: 1}
			case "file":
				f, err := os.Create(filepath.Join(b.TempDir(), "events.log"))
				if err != nil {
					b.Fatal(err)
				}
				b.Cleanup(func() { _ = f.Close() })
				cfg.Output = f
			}
			l := newLogger(b, cfg)
			b.Cleanup(func() {
				if err := l.Close(); err != nil {
					b.Error(err)
				}
			})
			ctx := b.Context()
			child := l.WithContext(ctx)
			s := l.Slog()
			b.ReportAllocs()
			if mode == "parallel" {
				b.ResetTimer()
				b.RunParallel(func(pb *testing.PB) {
					for pb.Next() {
						child.Info("job", zap.Int("count", 1))
					}
				})
				return
			}
			for b.Loop() {
				switch mode {
				case "per-call":
					l.WithContext(ctx).Info("job", zap.Int("count", 1))
				case "slog":
					s.InfoContext(ctx, "job", "count", 1)
				case "redaction":
					child.Infow("job", "authorization", "fake", "nested.token", "fake")
				default:
					child.Info("job", zap.Int("count", 1))
				}
			}
		})
	}
}
