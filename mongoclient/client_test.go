package mongoclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestOptions(t *testing.T) {
	c := Config{URI: "mongodb://example.invalid", Timeout: time.Second, CleanupTimeout: time.Second}
	for _, u := range []string{"invalid-SYNTHETIC", "mongodb+srv://example.invalid", "mongodb://example.invalid/?tls=true&tlsInsecure=true"} {
		c.URI = u
		if _, err := c.options(); !errors.Is(err, ErrConfig) {
			t.Fatal(err)
		}
	}
	c.URI = "mongodb://test:SYNTHETIC@example.invalid"
	b, _ := json.Marshal(c)
	if strings.Contains(fmt.Sprintf("%v%#v%s", c, c, b), "SYNTHETIC") {
		t.Fatal("credential leak")
	}
	c.MinPoolSize, c.MaxPoolSize = 3, 2
	if _, err := c.options(); !errors.Is(err, ErrConfig) {
		t.Fatal(err)
	}
	c.MaxPoolSize = 5
	c.TLS = &tls.Config{ServerName: "example.invalid"}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			o, err := c.options()
			if err != nil || o.TLSConfig == c.TLS || *o.MaxPoolSize != 5 || *o.MinPoolSize != 3 {
				t.Error(err)
			}
		})
	}
	wg.Wait()
}

func TestPingFailure(t *testing.T) {
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := l.Close(); err != nil {
			t.Error(err)
		}
	}()
	c := Config{URI: "mongodb://test:SYNTHETIC@" + l.Addr().String(), Timeout: 60 * time.Millisecond, CleanupTimeout: time.Second}
	client, err := Open(t.Context(), c)
	if client != nil || !errors.Is(err, ErrPing) || strings.Contains(err.Error(), "SYNTHETIC") {
		t.Fatal(err)
	}
}

func TestIntegration(t *testing.T) {
	uri := os.Getenv("GOBASE_MONGO_URI")
	if uri == "" {
		t.Skip("set GOBASE_MONGO_URI for a disposable instance")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	client, err := Open(ctx, Config{URI: uri, Timeout: 4 * time.Second, CleanupTimeout: time.Second})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if client.Disconnect(ctx) != nil {
			t.Error("disconnect")
		}
	}()
	db := client.Database("gobase_test_" + rand.Text())
	defer func() {
		if db.Drop(ctx) != nil {
			t.Error("drop test database")
		}
	}()
	c := db.Collection("sample")
	res, err := c.InsertOne(ctx, bson.M{"message": "hello"})
	if err != nil {
		t.Fatal("insert failed")
	}
	var row struct{ Message string }
	if err = c.FindOne(ctx, bson.M{"_id": res.InsertedID}).Decode(&row); err != nil || row.Message != "hello" {
		t.Fatal("find failed")
	}
}

func ExampleOpen() {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Open(ctx, Config{URI: "mongodb://127.0.0.1:27017", Timeout: time.Second, CleanupTimeout: time.Second})
	fmt.Println(errors.Is(err, context.Canceled))
	// Output: true
}
