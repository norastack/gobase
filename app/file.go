package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/pelletier/go-toml/v2"
	"go.yaml.in/yaml/v3"
)

// SearchPaths returns conventional directories in priority order. Passing
// them to Config.SearchPaths is opt-in: untrusted working directories must
// not supply configuration to privileged processes.
func SearchPaths(name string) []string {
	dirs := []string{"."}
	prefix, _, ok := strings.Cut(name, "-")
	if !ok || prefix == "" || filepath.Base(prefix) != prefix || prefix == "." || prefix == ".." {
		return dirs
	}
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, "."+prefix))
	}
	return append(dirs, filepath.Join("/etc", prefix))
}

func configPath(c Config, name, env string, explicit bool, path string) (string, error) {
	if c.NoConfig {
		return "", nil
	}
	if explicit {
		if strings.TrimSpace(path) == "" {
			return "", errors.New("app: --config requires a nonempty path")
		}
		return path, nil
	}
	if path := os.Getenv(env); path != "" {
		return path, nil
	}
	if c.ConfigFile != "" {
		return c.ConfigFile, nil
	}
	for _, dir := range c.SearchPaths {
		for _, ext := range []string{".yaml", ".yml", ".json", ".toml"} {
			path := filepath.Join(dir, name+ext)
			if _, err := os.Stat(path); err == nil {
				return path, nil
			} else if !errors.Is(err, os.ErrNotExist) {
				return "", err
			}
		}
	}
	return "", nil
}

// Validate keys before Viper folds case or joins dotted paths. JSON tokens
// retain both duplicate keys and the original decimal spelling of integers.
func readFile(path string) (map[string]any, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var root map[string]any
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		var v any
		v, err = jsonValue(d, 0)
		if err == nil {
			root, _ = v.(map[string]any)
			if _, tail := d.Token(); tail != io.EOF {
				return nil, errors.New("unexpected trailing JSON")
			}
		}
	case ".yml", ".yaml":
		d := yaml.NewDecoder(bytes.NewReader(data))
		err = d.Decode(&root)
		if err == nil && d.Decode(new(any)) != io.EOF {
			return nil, errors.New("expected one YAML document")
		}
	case ".toml":
		err = toml.Unmarshal(data, &root)
	default:
		return nil, errors.New("expected .json, .yaml, .yml or .toml")
	}
	if err != nil {
		return nil, err
	}
	if root == nil {
		return nil, errors.New("configuration must be an object")
	}
	return root, nil
}

func jsonValue(d *json.Decoder, depth int) (any, error) {
	if depth > 64 {
		return nil, errors.New("configuration nesting exceeds 64 levels")
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	// mapstructure's string hooks expect a plain string, not a named
	// json.Number. Keep the decimal lexeme intact until type conversion.
	if n, ok := token.(json.Number); ok {
		return n.String(), nil
	}
	switch token {
	case json.Delim('{'):
		m := make(map[string]any)
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			k, ok := key.(string)
			if !ok {
				return nil, errors.New("invalid JSON object key")
			}
			if _, exists := m[k]; exists {
				return nil, fmt.Errorf("duplicate key %q at byte %d", k, d.InputOffset())
			}
			m[k], err = jsonValue(d, depth+1)
			if err != nil {
				return nil, err
			}
		}
		_, err = d.Token()
		return m, err
	case json.Delim('['):
		var list []any
		for d.More() {
			v, err := jsonValue(d, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
		_, err = d.Token()
		return list, err
	default:
		return token, nil
	}
}

func flatten(m map[string]any, prefix string, values map[string]any) error {
	names := make([]string, 0, len(m))
	for k := range m {
		names = append(names, k)
	}
	sort.Slice(names, func(i, j int) bool { return strings.ToLower(names[i]) < strings.ToLower(names[j]) })
	seen := make(map[string]bool)
	for _, raw := range names {
		name := strings.ToLower(raw)
		key := prefix + name
		if name == "" || strings.HasPrefix(name, ".") || strings.HasSuffix(name, ".") || strings.Contains(name, "..") || seen[name] {
			return fmt.Errorf("invalid or repeated key %q", key)
		}
		seen[name] = true
		for i := range name {
			if name[i] == '.' && seen[name[:i]] {
				return fmt.Errorf("mixed dotted and nested keys under %q", prefix+name[:i])
			}
		}
		value := m[raw]
		if value == nil {
			return fmt.Errorf("null value for %q", key)
		}
		if nested, ok := value.(map[string]any); ok {
			if len(nested) == 0 {
				return fmt.Errorf("empty section %q", key)
			}
			if err := flatten(nested, key+".", values); err != nil {
				return err
			}
			continue
		}
		if list, ok := value.([]any); ok {
			for _, item := range list {
				switch item.(type) {
				case nil, map[string]any, map[any]any, []any:
					return fmt.Errorf("expected only scalar values in %q", key)
				}
			}
		}
		if _, bad := value.(map[any]any); bad {
			return fmt.Errorf("invalid mapping keys under %q", key)
		}
		if _, dup := values[key]; dup {
			return fmt.Errorf("duplicate path %q", key)
		}
		values[key] = value
	}
	return nil
}
