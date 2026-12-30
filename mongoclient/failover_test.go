package mongoclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
)

// TestReplicaFailover is a read-only probe. Only scripts/failover.py initiates
// the replica set and requests elections, via exec on its own container IDs.
func TestReplicaFailover(t *testing.T) {
	raw := os.Getenv("GOBASE_MONGO_FAILOVER")
	if raw == "" {
		t.Skip("run python3 scripts/failover.py for the disposable replica set")
	}
	var run struct {
		Replica string
		Nodes   []string
		Primary int
	}
	if json.Unmarshal([]byte(raw), &run) != nil ||
		!regexp.MustCompile(`^gobase[0-9a-f]{24}$`).MatchString(run.Replica) ||
		len(run.Nodes) != 3 || run.Primary < 0 || run.Primary >= len(run.Nodes) {
		t.Fatal("invalid disposable replica set")
	}
	seen := make(map[netip.AddrPort]bool)
	for _, node := range run.Nodes {
		addr, err := netip.ParseAddrPort(node)
		if err != nil || addr.Addr() != netip.MustParseAddr("127.0.0.1") || addr.Port() == 0 || seen[addr] {
			t.Fatal("expected three distinct loopback bindings")
		}
		seen[addr] = true
	}
	for i, node := range run.Nodes {
		t.Run(fmt.Sprintf("node%d", i), func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
			defer cancel()
			uri := "mongodb://" + node + "/?directConnection=true&replicaSet=" + run.Replica
			// Check hello independently so an unreachable node cannot count
			// as a successful rejection of a reachable secondary.
			driver, err := mongo.Connect(options.Client().ApplyURI(uri))
			if err != nil {
				t.Fatal(err)
			}
			defer disconnectReplica(t, driver)
			var hello struct {
				SetName   string `bson:"setName"`
				Me        string `bson:"me"`
				Writable  bool   `bson:"isWritablePrimary"`
				Secondary bool   `bson:"secondary"`
			}
			if err := driver.Database("admin").RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Decode(&hello); err != nil {
				t.Fatal(err)
			}
			primary := i == run.Primary
			if hello.SetName != run.Replica || hello.Me != fmt.Sprintf("node%d:27017", i) || hello.Writable != primary || hello.Secondary == primary {
				t.Fatalf("unexpected hello %+v", hello)
			}
			client, err := Open(ctx, Config{URI: uri, Timeout: 3 * time.Second, CleanupTimeout: time.Second})
			if client != nil {
				defer disconnectReplica(t, client)
			}
			if primary {
				if client == nil || err != nil {
					t.Fatal("primary rejected", err)
				}
			} else if client != nil || !errors.Is(err, ErrPing) || errors.Is(err, ErrCleanup) || errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil {
				t.Fatal("expected live secondary rejection", err)
			}
		})
	}
}

func disconnectReplica(t *testing.T, client *mongo.Client) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := client.Disconnect(ctx); err != nil {
		t.Error(err)
	}
}
