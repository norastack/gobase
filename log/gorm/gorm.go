// Package gorm provides a parameter-filtering GORM logger.
package gorm

import (
	"context"
	"errors"
	"time"

	"github.com/norastack/gobase/log"
	"go.uber.org/zap"
	"gorm.io/gorm"
	gl "gorm.io/gorm/logger"
)

// Config controls SQL events independently of the process threshold.
type Config struct {
	Level                gl.LogLevel   // Defaults to Warn.
	SlowThreshold        time.Duration // Defaults to 200ms. Negative disables slow warnings.
	IgnoreRecordNotFound bool
	// IncludeSQL enables parameterized SQL text. Raw SQL may contain literals.
	IncludeSQL bool
}

type adapter struct {
	logger *log.Logger
	cfg    Config
}

var _ gorm.ParamsFilter = (*adapter)(nil)

// New attaches a GORM logger without changing the instance's level.
func New(l *log.Logger, c Config) gl.Interface {
	if c.Level == 0 {
		c.Level = gl.Warn
	}
	if c.SlowThreshold == 0 {
		c.SlowThreshold = 200 * time.Millisecond
	}
	return &adapter{l.AddCallerSkip(1), c}
}

func (a adapter) LogMode(level gl.LogLevel) gl.Interface {
	a.cfg.Level = level
	return &a
}

// ParamsFilter suppresses bind values before the dialect renders the SQL.
func (a *adapter) ParamsFilter(_ context.Context, sql string, _ ...any) (string, []any) {
	return sql, nil
}

// GORM's diagnostic arguments can include complete SQL and driver errors.
// Keep the message template and omit substitutions by default.
func (a *adapter) Info(ctx context.Context, msg string, _ ...any) {
	if a.cfg.Level >= gl.Info {
		a.logger.WithContext(ctx).Info(msg)
	}
}
func (a *adapter) Warn(ctx context.Context, msg string, _ ...any) {
	if a.cfg.Level >= gl.Warn {
		a.logger.WithContext(ctx).Warn(msg)
	}
}
func (a *adapter) Error(ctx context.Context, msg string, _ ...any) {
	if a.cfg.Level >= gl.Error {
		a.logger.WithContext(ctx).Error(msg)
	}
}

// A driver may wrap a typed nil. If matching fails we still log the failure.
func recordNotFound(err error) (matched bool) {
	defer func() {
		if recover() != nil {
			matched = false
		}
	}()
	return errors.Is(err, gorm.ErrRecordNotFound)
}

func (a *adapter) Trace(ctx context.Context, begin time.Time, fc func() (string, int64), err error) {
	if a.cfg.Level <= gl.Silent {
		return
	}
	elapsed := time.Since(begin)
	level := zap.InfoLevel
	switch {
	case err != nil:
		if a.cfg.IgnoreRecordNotFound && recordNotFound(err) {
			return
		}
		level = zap.ErrorLevel
	case a.cfg.SlowThreshold > 0 && elapsed > a.cfg.SlowThreshold && a.cfg.Level >= gl.Warn:
		level = zap.WarnLevel
	case a.cfg.Level < gl.Info:
		return
	}
	if !a.logger.Enabled(level) {
		return
	}
	sql, rows := fc()
	fields := []zap.Field{zap.Duration("duration_ms", elapsed)}
	if rows >= 0 {
		fields = append(fields, zap.Int64("rows_affected", rows))
	}
	if a.cfg.IncludeSQL {
		fields = append(fields, zap.String("sql", sql))
	}
	l := a.logger.WithContext(ctx)
	switch level {
	case zap.ErrorLevel:
		l.Error("database query failed", append(fields, log.ErrorFields(err)...)...)
	case zap.WarnLevel:
		l.Warn("slow database query", fields...)
	default:
		l.Info("database query completed", fields...)
	}
}
