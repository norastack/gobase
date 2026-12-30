package log

import (
	"strings"
	"time"

	"go.uber.org/zap"
	"go.uber.org/zap/zapcore"
)

func reserved(key string) bool {
	switch key {
	case "time", "level", "msg", "caller", "logger", "stacktrace", "service", "schema_version":
		return true
	}
	return false
}

// Accept only explicit field names, never arbitrary text as a key.
func validKey(key string) bool {
	if len(key) == 0 || len(key) > 256 {
		return false
	}
	for i, c := range key {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && (c >= '0' && c <= '9' || c == '_' || c == '-' || c == '.') {
			continue
		}
		return false
	}
	return true
}

// A field is ASCII after validation. Normalize once and check sensitive
// components and dotted prefixes as well as the full path.
func (s *shared) sensitive(key string) bool {
	var buf [256]byte
	if len(key) > len(buf) {
		return true
	}
	n, start := 0, 0
	for i := 0; i < len(key); i++ {
		c := key[i]
		if c == '.' {
			if s.secret(buf[start:n]) || start > 0 && s.secret(buf[:n]) {
				return true
			}
			start = n
			continue
		}
		if c == '_' || c == '-' {
			continue
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[n] = c
		n++
	}
	return s.secret(buf[:n]) || start > 0 && s.secret(buf[start:n])
}

func normalize(k string) string {
	return strings.Map(func(c rune) rune {
		if c == '_' || c == '-' || c == '.' {
			return -1
		}
		if c >= 'A' && c <= 'Z' {
			return c + 'a' - 'A'
		}
		return c
	}, k)
}

func (s *shared) secret(key []byte) bool {
	if _, ok := s.redact[string(key)]; ok {
		return true
	}
	for _, suffix := range []string{
		"password", "passwd", "token", "secret", "apikey", "privatekey", "secretkey",
		"accesskey", "authorization", "cookie", "credential", "credentials", "connectionstring", "dsn",
	} {
		if len(key) >= len(suffix) && string(key[len(key)-len(suffix):]) == suffix {
			return true
		}
	}
	return false
}

// Only permit scalar fields. In particular, do not run arbitrary marshaling,
// String or Error methods, which may expose credentials or inject extra keys.
func scalar(t zapcore.FieldType) bool {
	switch t {
	case zapcore.BoolType, zapcore.DurationType, zapcore.Float64Type, zapcore.Float32Type,
		zapcore.Int64Type, zapcore.Int32Type, zapcore.Int16Type, zapcore.Int8Type,
		zapcore.Uint64Type, zapcore.Uint32Type, zapcore.Uint16Type, zapcore.Uint8Type,
		zapcore.StringType, zapcore.TimeType, zapcore.TimeFullType:
		return true
	}
	return false
}

// filter never mutates the caller's backing array. A namespace scopes all
// subsequent fields, including future writes through a derived logger.
func (l *Logger) filter(fields []Field) ([]Field, string) {
	prefix := l.prefix
	var out []Field
	var seen map[string]struct{}
	if len(fields) > 8 {
		seen = make(map[string]struct{}, len(fields))
	}
	for i, f := range fields {
		if f.Type == zapcore.NamespaceType {
			if !validKey(f.Key) || len(prefix)+len(f.Key) > 255 {
				prefix = "." // Invalid scope. Never promote its children to the root.
				l.state.rejected.Add(1)
			} else {
				prefix += f.Key + "."
			}
			if out == nil {
				out = make([]Field, i, len(fields))
				copy(out, fields[:i])
			}
			continue
		}
		if prefix != "" {
			f.Key = prefix + f.Key
		}
		_, bound := l.bound[f.Key]
		_, contextKey := l.state.config.ContextFields[f.Key]
		reject := f.Type == zapcore.SkipType || !validKey(f.Key) || reserved(f.Key) || bound || contextKey
		if !reject {
			if seen != nil {
				_, reject = seen[f.Key]
				seen[f.Key] = struct{}{}
			} else {
				prev := out
				if prev == nil {
					prev = fields[:i]
				}
				for _, other := range prev {
					if other.Key == f.Key {
						reject = true
						break
					}
				}
			}
		}
		changed := prefix != ""
		if !reject {
			if !scalar(f.Type) || l.state.sensitive(f.Key) {
				l.state.redacted.Add(1)
				f = zap.String(f.Key, "[REDACTED]")
				changed = true
			} else if f.Type == zapcore.DurationType {
				f = zap.Float64(f.Key, float64(f.Integer)/float64(time.Millisecond))
				changed = true
			} else if f.Type == zapcore.TimeType || f.Type == zapcore.TimeFullType {
				t := time.Unix(0, f.Integer)
				if f.Type == zapcore.TimeFullType {
					var ok bool
					t, ok = f.Interface.(time.Time)
					if !ok {
						l.state.rejected.Add(1)
						reject = true
					}
				}
				f = zap.String(f.Key, t.UTC().Format(time.RFC3339Nano))
				changed = true
			}
		}
		if out == nil && (changed || reject) {
			out = make([]Field, i, len(fields))
			copy(out, fields[:i])
		}
		if reject {
			if f.Type != zapcore.SkipType {
				l.state.rejected.Add(1)
			}
		} else if out != nil {
			out = append(out, f)
		}
	}
	if out == nil {
		return fields, prefix
	}
	return out, prefix
}
