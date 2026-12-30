//go:build cgo

package gorm_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/norastack/gobase/log"
	adapter "github.com/norastack/gobase/log/gorm"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gl "gorm.io/gorm/logger"
)

func TestRealBindParameters(t *testing.T) {
	var b bytes.Buffer
	l, err := log.New(log.Config{Service: "db", Output: &b})
	if err != nil {
		t.Fatal(err)
	}
	a := adapter.New(l, adapter.Config{IncludeSQL: true}).LogMode(gl.Info)
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: a})
	if err != nil {
		t.Fatal(err)
	}
	pool, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := pool.Close(); err != nil {
			t.Error(err)
		}
	}()
	if err := db.Exec("CREATE TABLE accounts (credential TEXT)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO accounts VALUES (?)", "SECRET_CANARY").Error; err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(b.String(), "INSERT INTO accounts VALUES (?)") || strings.Contains(b.String(), "SECRET_CANARY") {
		t.Fatal(b.String())
	}
}
