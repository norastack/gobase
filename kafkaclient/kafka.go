// Package kafkaclient configures kafka-go readers and writers with explicit
// authentication, acknowledgement and shutdown policies. Construction is
// local and does not prove broker availability.
package kafkaclient

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/segmentio/kafka-go"
	"github.com/segmentio/kafka-go/sasl"
	"github.com/segmentio/kafka-go/sasl/plain"
	"github.com/segmentio/kafka-go/sasl/scram"
)

var ErrConfig = errors.New("kafkaclient: invalid configuration")

// Config is shared by reader and writer constructors. Timeout is required.
// SASL accepts PLAIN, SCRAM-SHA-256 and SCRAM-SHA-512, always over TLS.
type Config struct {
	Brokers       []string
	Topic         string
	ClientID      string
	Timeout       time.Duration
	TLS           *tls.Config `json:"-"`
	SASLMechanism string
	Username      string `json:"-"`
	Password      string `json:"-"`
}

func (Config) String() string   { return "kafkaclient.Config{redacted}" }
func (Config) GoString() string { return "kafkaclient.Config{redacted}" }

func (c Config) dialer() (*kafka.Dialer, error) {
	if len(c.Brokers) == 0 || c.Timeout <= 0 || c.Topic == "" || len(c.Topic) > 249 || c.Topic == "." || c.Topic == ".." {
		return nil, ErrConfig
	}
	for _, b := range c.Topic {
		if !(b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '_' || b == '-' || b == '.') {
			return nil, ErrConfig
		}
	}
	for _, addr := range c.Brokers {
		host, p, err := net.SplitHostPort(addr)
		port, e := strconv.ParseUint(p, 10, 16)
		if err != nil || e != nil || host == "" || port == 0 || strings.ContainsAny(host, "/@?# \n\r\t") {
			return nil, ErrConfig
		}
	}
	d := &kafka.Dialer{ClientID: c.ClientID, Timeout: c.Timeout}
	if c.TLS != nil {
		if c.TLS.InsecureSkipVerify || c.TLS.MinVersion != 0 && c.TLS.MinVersion < tls.VersionTLS12 {
			return nil, ErrConfig
		}
		d.TLS = c.TLS.Clone()
	}
	mechanism, err := c.mechanism()
	if err != nil {
		return nil, err
	}
	d.SASLMechanism = mechanism
	return d, nil
}

func (c Config) mechanism() (sasl.Mechanism, error) {
	if c.SASLMechanism == "" && c.Username == "" && c.Password == "" {
		return nil, nil
	}
	if c.TLS == nil || c.Username == "" || c.Password == "" {
		return nil, ErrConfig
	}
	var algorithm scram.Algorithm
	switch strings.ToUpper(c.SASLMechanism) {
	case "PLAIN":
		return plain.Mechanism{Username: c.Username, Password: c.Password}, nil
	case "SCRAM-SHA-256":
		algorithm = scram.SHA256
	case "SCRAM-SHA-512":
		algorithm = scram.SHA512
	default:
		return nil, ErrConfig
	}
	m, err := scram.Mechanism(algorithm, c.Username, c.Password)
	if err != nil {
		return nil, ErrConfig
	}
	return m, nil
}

// ReaderConfig requires exactly one of GroupID and Partition. An explicit
// partition zero is different from an unset partition. Zero CommitInterval
// requests synchronous commits for consumer groups.
type ReaderConfig struct {
	Config
	GroupID                           string
	Partition                         *int
	QueueCapacity, MinBytes, MaxBytes int
	MaxWait, CommitInterval           time.Duration
}

// NewReader creates a kafka-go reader. A group reader starts background
// coordination immediately. The caller must Close the returned reader.
func NewReader(c ReaderConfig) (*kafka.Reader, error) {
	d, err := c.dialer()
	if err != nil {
		return nil, err
	}
	if (c.GroupID == "") == (c.Partition == nil) || strings.TrimSpace(c.GroupID) != c.GroupID ||
		c.QueueCapacity < 0 || c.MaxWait < 0 || c.CommitInterval < 0 || c.Partition != nil && c.CommitInterval != 0 {
		return nil, ErrConfig
	}
	r := kafka.ReaderConfig{Brokers: slices.Clone(c.Brokers), Topic: c.Topic, Dialer: d, GroupID: c.GroupID,
		QueueCapacity: c.QueueCapacity, MinBytes: c.MinBytes, MaxBytes: c.MaxBytes,
		MaxWait: c.MaxWait, CommitInterval: c.CommitInterval}
	if c.Partition != nil {
		r.Partition = *c.Partition
	}
	if r.MaxBytes == 0 {
		r.MaxBytes = 1 << 20
	}
	if r.Validate() != nil {
		return nil, ErrConfig
	}
	return kafka.NewReader(r), nil
}

// WriterConfig requires an explicit acknowledgement mode, including zero.
// Asynchronous delivery also requires a completion handler. The handler
// must be concurrency safe and must not call Close or wait for Shutdown.
type WriterConfig struct {
	Config
	RequiredAcks           *kafka.RequiredAcks
	Async                  bool
	Completion             func([]kafka.Message, error) `json:"-"`
	BatchSize, MaxAttempts int
	BatchBytes             int64
	BatchTimeout           time.Duration
	AllowAutoTopicCreation bool
}

// Writer owns its private transport and drains accepted messages on close.
type Writer struct {
	writer    *kafka.Writer
	transport *kafka.Transport
	once      sync.Once
	done      chan struct{}
	err       error
}

// NewWriter validates all settings locally. No broker probe is performed.
func NewWriter(c WriterConfig) (*Writer, error) {
	d, err := c.dialer()
	if err != nil {
		return nil, err
	}
	if c.RequiredAcks == nil || *c.RequiredAcks != kafka.RequireAll && *c.RequiredAcks != kafka.RequireOne && *c.RequiredAcks != kafka.RequireNone ||
		c.Async && c.Completion == nil || c.BatchSize < 0 || c.BatchBytes < 0 || c.BatchTimeout < 0 || c.MaxAttempts < 0 {
		return nil, ErrConfig
	}
	transport := &kafka.Transport{ClientID: d.ClientID, TLS: d.TLS, SASL: d.SASLMechanism, DialTimeout: d.Timeout}
	w := &kafka.Writer{
		Addr: kafka.TCP(c.Brokers...), Topic: c.Topic, Balancer: &kafka.LeastBytes{},
		RequiredAcks: *c.RequiredAcks, Async: c.Async, Completion: c.Completion,
		ReadTimeout: c.Timeout, WriteTimeout: c.Timeout, Transport: transport,
		BatchSize: c.BatchSize, BatchBytes: c.BatchBytes, BatchTimeout: c.BatchTimeout,
		MaxAttempts: c.MaxAttempts, AllowAutoTopicCreation: c.AllowAutoTopicCreation,
	}
	return &Writer{writer: w, transport: transport, done: make(chan struct{})}, nil
}

// WriteMessages follows kafka-go delivery semantics. A timeout does not
// guarantee that the broker rejected the messages.
func (w *Writer) WriteMessages(ctx context.Context, messages ...kafka.Message) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	return w.writer.WriteMessages(ctx, messages...)
}

// Stats obtains current writer statistics.
func (w *Writer) Stats() kafka.WriterStats { return w.writer.Stats() }

// Shutdown begins one shared flush. A deadline bounds this caller's wait,
// not the outstanding sends. A later Close can wait for the same flush.
func (w *Writer) Shutdown(ctx context.Context) error {
	w.once.Do(func() {
		go func() {
			w.err = w.writer.Close()
			w.transport.CloseIdleConnections()
			close(w.done)
		}()
	})
	select {
	case <-w.done:
		return w.err
	default:
	}
	select {
	case <-w.done:
		return w.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

// Close waits for all sends and completion callbacks to finish.
func (w *Writer) Close() error { return w.Shutdown(context.Background()) }
