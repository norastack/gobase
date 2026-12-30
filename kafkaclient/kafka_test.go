package kafkaclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

func cfg() Config {
	return Config{Brokers: []string{"127.0.0.1:12345"}, Topic: "events", Timeout: time.Second}
}

func TestWriter(t *testing.T) {
	for _, ack := range []kafka.RequiredAcks{kafka.RequireAll, kafka.RequireOne, kafka.RequireNone} {
		c := WriterConfig{Config: cfg(), RequiredAcks: &ack}
		w, err := NewWriter(c)
		if err != nil {
			t.Fatal(err)
		}
		if w.writer.RequiredAcks != ack || w.writer.Async {
			t.Fatal("ack mapping")
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if !errors.Is(w.WriteMessages(ctx, kafka.Message{}), context.Canceled) {
			t.Fatal("ignored cancellation")
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if err := w.Close(); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
	}
	for _, c := range []WriterConfig{{Config: cfg()}, {Config: cfg(), RequiredAcks: new(kafka.RequiredAcks(3))}, {Config: cfg(), RequiredAcks: new(kafka.RequireOne), Async: true}, {Config: cfg(), RequiredAcks: new(kafka.RequireAll), BatchBytes: -1}} {
		if _, err := NewWriter(c); !errors.Is(err, ErrConfig) {
			t.Fatal(err)
		}
	}
}

func TestAuthAndReader(t *testing.T) {
	c := cfg()
	c.Username, c.Password = "test", "SYNTHETIC"
	c.SASLMechanism = "Plain"
	if _, err := c.dialer(); !errors.Is(err, ErrConfig) {
		t.Fatal("plaintext credentials")
	}
	c.TLS = &tls.Config{ServerName: "broker.invalid"}
	for _, mechanism := range []string{"Plain", "scRam-sha-256", "SCRAM-SHA-512"} {
		c.SASLMechanism = mechanism
		d, err := c.dialer()
		if err != nil || d.SASLMechanism.Name() != strings.ToUpper(mechanism) || d.TLS == c.TLS {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(c)
	if strings.Contains(fmt.Sprintf("%v%#v%s", c, c, b), "SYNTHETIC") {
		t.Fatal("credential leak")
	}
	c.SASLMechanism = "invalid"
	if _, err := c.dialer(); !errors.Is(err, ErrConfig) {
		t.Fatal(err)
	}
	for _, c := range []ReaderConfig{{Config: cfg()}, {Config: cfg(), GroupID: "g", Partition: new(0)}, {Config: cfg(), Partition: new(-1)}, {Config: cfg(), Partition: new(0), MaxBytes: 1, MinBytes: 2}} {
		if _, err := NewReader(c); !errors.Is(err, ErrConfig) {
			t.Fatal(err)
		}
	}
	r, err := NewReader(ReaderConfig{Config: cfg(), Partition: new(0)})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if r.Config().Partition != 0 {
		t.Fatal("zero partition lost")
	}
}

func TestIntegration(t *testing.T) {
	addr := os.Getenv("GOBASE_KAFKA_ADDR")
	if addr == "" {
		t.Skip("set GOBASE_KAFKA_ADDR for a disposable broker")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c := Config{Brokers: []string{addr}, Topic: "gobase-test-" + rand.Text(), Timeout: 5 * time.Second}
	transport := &kafka.Transport{DialTimeout: c.Timeout}
	defer transport.CloseIdleConnections()
	admin := &kafka.Client{Addr: kafka.TCP(addr), Transport: transport, Timeout: c.Timeout}
	created, err := admin.CreateTopics(ctx, &kafka.CreateTopicsRequest{Topics: []kafka.TopicConfig{{Topic: c.Topic, NumPartitions: 1, ReplicationFactor: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Errors[c.Topic]; err != nil {
		t.Fatal(err)
	}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		res, err := admin.DeleteTopics(cleanup, &kafka.DeleteTopicsRequest{Topics: []string{c.Topic}})
		if err != nil {
			t.Error(err)
		} else if res.Errors[c.Topic] != nil {
			t.Error(res.Errors[c.Topic])
		}
	}()
	w, err := NewWriter(WriterConfig{Config: c, RequiredAcks: new(kafka.RequireAll), BatchSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err = w.WriteMessages(ctx, kafka.Message{Value: []byte("first")}); err != nil {
		t.Fatal(err)
	}
	completed := make(chan error, 1)
	async, err := NewWriter(WriterConfig{Config: c, RequiredAcks: new(kafka.RequireOne), BatchSize: 1, Async: true, Completion: func(_ []kafka.Message, e error) { completed <- e }})
	if err != nil {
		t.Fatal(err)
	}
	defer async.Close()
	if err = async.WriteMessages(ctx, kafka.Message{Value: []byte("second")}); err != nil {
		t.Fatal(err)
	}
	if err = async.Shutdown(ctx); err != nil {
		t.Fatal(err)
	}
	select {
	case e := <-completed:
		if e != nil {
			t.Fatal(e)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	r, err := NewReader(ReaderConfig{Config: c, Partition: new(0), MaxWait: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	for _, want := range []string{"first", "second"} {
		got, err := r.FetchMessage(ctx)
		if err != nil || string(got.Value) != want {
			t.Fatal("read", err)
		}
	}
	group, err := NewReader(ReaderConfig{Config: c, GroupID: "group-" + rand.Text(), MaxWait: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer group.Close()
	m, err := group.FetchMessage(ctx)
	if err != nil || string(m.Value) != "first" {
		t.Fatal("group", err)
	}
	if err = group.CommitMessages(ctx, m); err != nil {
		t.Fatal(err)
	}
}

func ExampleNewWriter() {
	w, err := NewWriter(WriterConfig{Config: Config{Topic: "items", Timeout: time.Second, Brokers: []string{"127.0.0.1:9092"}}, RequiredAcks: new(kafka.RequireAll)})
	if err != nil {
		panic(err)
	}
	fmt.Println(w.Close())
	// Output: <nil>
}
