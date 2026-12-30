// Package mongoclient opens a MongoDB v2 client and verifies primary
// availability before transferring ownership. It never formats a URI or
// driver failure. Callers select database, collection and operation policies.
package mongoclient

import (
	"context"
	"crypto/tls"
	"errors"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.mongodb.org/mongo-driver/v2/mongo"
	"go.mongodb.org/mongo-driver/v2/mongo/options"
	"go.mongodb.org/mongo-driver/v2/mongo/readpref"
)

var (
	ErrConfig  = errors.New("mongoclient: invalid configuration")
	ErrConnect = errors.New("mongoclient: connect failed")
	ErrPing    = errors.New("mongoclient: primary probe failed")
	ErrCleanup = errors.New("mongoclient: cleanup failed")
)

// Config uses a trusted mongodb:// URI with explicit hosts. Timeout limits
// startup. CleanupTimeout is a separate budget for failed startup. Zero
// pool sizes preserve the URI or driver settings.
type Config struct {
	URI                      string      `json:"-"`
	TLS                      *tls.Config `json:"-"`
	Timeout, CleanupTimeout  time.Duration
	MinPoolSize, MaxPoolSize uint64
}

func (Config) String() string   { return "mongoclient.Config{redacted}" }
func (Config) GoString() string { return "mongoclient.Config{redacted}" }

// Avoid implicit driver logging of deployment details from environment flags.
type discard struct{}

func (discard) Info(int, string, ...any)    {}
func (discard) Error(error, string, ...any) {}

func (c Config) options() (*options.ClientOptions, error) {
	// SRV resolution happens during ApplyURI outside a context. Accept
	// direct seeds only to keep request cancellation meaningful.
	if c.Timeout <= 0 || c.CleanupTimeout <= 0 || !strings.HasPrefix(c.URI, "mongodb://") {
		return nil, ErrConfig
	}
	o := options.Client().ApplyURI(c.URI).SetConnectTimeout(c.Timeout).SetServerSelectionTimeout(c.Timeout).
		SetLoggerOptions(options.Logger().SetSink(discard{}))
	if c.MaxPoolSize > 0 {
		o.SetMaxPoolSize(c.MaxPoolSize)
	}
	if c.MinPoolSize > 0 {
		o.SetMinPoolSize(c.MinPoolSize)
	}
	if o.TLSConfig != nil && (o.TLSConfig.InsecureSkipVerify || c.TLS != nil) {
		return nil, ErrConfig
	}
	if c.TLS != nil {
		if c.TLS.InsecureSkipVerify || c.TLS.MinVersion != 0 && c.TLS.MinVersion < tls.VersionTLS12 {
			return nil, ErrConfig
		}
		o.SetTLSConfig(c.TLS.Clone())
	}
	if o.Validate() != nil {
		return nil, ErrConfig
	}
	return o, nil
}

// In a direct connection the driver's single-server selection can send
// Ping to a secondary even with Primary read preference. Require the server
// to affirm its role. Standalone servers also report writable primary.
func probe(ctx context.Context, client *mongo.Client, direct bool) error {
	if err := client.Ping(ctx, readpref.Primary()); err != nil || !direct {
		return err
	}
	db := client.Database("admin")
	field := "isWritablePrimary"
	reply, err := db.RunCommand(ctx, bson.D{{Key: "hello", Value: 1}}).Raw()
	var cmd mongo.CommandError
	if errors.As(err, &cmd) && cmd.HasErrorCode(59) { // CommandNotFound on older servers
		field = "ismaster"
		reply, err = db.RunCommand(ctx, bson.D{{Key: "isMaster", Value: 1}}).Raw()
	}
	if err != nil {
		return err
	}
	writable, _ := reply.Lookup(field).BooleanOK()
	readOnly, _ := reply.Lookup("readOnly").BooleanOK()
	secondary, _ := reply.Lookup("secondary").BooleanOK()
	if !writable || readOnly || secondary {
		return ErrPing
	}
	return nil
}

// Open returns a caller-owned client. Disconnect it with an independent
// shutdown context after draining database operations.
func Open(ctx context.Context, c Config) (*mongo.Client, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	start, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	o, err := c.options()
	if err != nil {
		return nil, err
	}
	if err = start.Err(); err != nil {
		return nil, err
	}
	client, err := mongo.Connect(o)
	if err != nil {
		return nil, errors.Join(ErrConnect, start.Err())
	}
	if err = probe(start, client, o.Direct != nil && *o.Direct); err == nil && start.Err() == nil {
		return client, nil
	}
	budget := start.Err()
	if budget == nil && mongo.IsTimeout(err) {
		budget = context.DeadlineExceeded
	}
	cleanup, stop := context.WithTimeout(context.WithoutCancel(ctx), c.CleanupTimeout)
	defer stop()
	if client.Disconnect(cleanup) != nil {
		return nil, errors.Join(ErrPing, budget, ErrCleanup, cleanup.Err())
	}
	return nil, errors.Join(ErrPing, budget)
}
