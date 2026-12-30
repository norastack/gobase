package log_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
)

func ExampleLogger_WithContext() {
	type requestIDKey struct{}
	var output bytes.Buffer
	logger, err := log.New(log.Config{
		Service: "gateway",
		Output:  &output,
		ContextFields: map[string]func(context.Context) string{
			"request_id": func(ctx context.Context) string {
				id, _ := ctx.Value(requestIDKey{}).(string)
				return id
			},
		},
	})
	if err != nil {
		panic(err)
	}

	ctx := context.WithValue(context.Background(), requestIDKey{}, "req_42")
	logger.WithContext(ctx).Error("upstream failed",
		zap.Int("status", 504),
		zap.String("error_code", "upstream_timeout"),
	)
	var entry map[string]any
	if err := json.Unmarshal(output.Bytes(), &entry); err != nil {
		panic(err)
	}
	fmt.Println(entry["service"], entry["request_id"], entry["status"], entry["error_code"])
	// Output: gateway req_42 504 upstream_timeout
}

func ExampleNew() {
	var normal, priority bytes.Buffer
	logger, err := log.New(log.Config{
		Service:            "worker",
		Output:             &normal,
		HighPriorityOutput: &priority,
		Sampling:           &log.SamplingConfig{Tick: time.Minute, Initial: 2, Thereafter: 3},
	})
	if err != nil {
		panic(err)
	}

	worker := logger.With(zap.String("component", "cleanup"))
	for i := 1; i <= 5; i++ {
		worker.Info("batch completed", zap.Int("batch", i))
		worker.Warn("retry scheduled", zap.Int("batch", i))
	}
	fmt.Println(bytes.Count(normal.Bytes(), []byte("\n")), bytes.Count(priority.Bytes(), []byte("\n")), logger.Stats().SampledOut)
	// Output: 3 5 2
}
