package store_test

import (
	"bytes"
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/norastack/gobase/log"
	"github.com/norastack/gobase/log/store"
)

func TestError(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "db", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	store.New(l).Error(t.Context(), fmt.Errorf("CANARY: %w", context.Canceled), "lookup failed", "token", "CANARY")
	if !strings.Contains(b.String(), "canceled") || strings.Contains(b.String(), "CANARY") {
		t.Fatal(b.String())
	}
}
