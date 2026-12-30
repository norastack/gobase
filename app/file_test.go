package app

import (
	"bytes"
	"encoding/json"
	"testing"
)

func FuzzJSONInput(f *testing.F) {
	f.Add([]byte(`{"server":{"limit":9007199254740993}}`))
	f.Add([]byte(`{"a":1,"A":2}`))
	f.Add([]byte(`{"a":{"b":1},"a.b":2}`))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 16<<10 {
			return
		}
		d := json.NewDecoder(bytes.NewReader(data))
		d.UseNumber()
		value, err := jsonValue(d, 0)
		if err != nil {
			return
		}
		if root, ok := value.(map[string]any); ok {
			values := map[string]any{}
			if err := flatten(root, "", values); err == nil {
				for key, value := range values {
					if key == "" || value == nil {
						t.Fatal("empty leaf accepted")
					}
				}
			}
		}
	})
}
