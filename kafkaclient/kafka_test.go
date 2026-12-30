package kafkaclient

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/segmentio/kafka-go"
)

func closeKafka(t *testing.T, c io.Closer) {
	t.Helper()
	if err := c.Close(); err != nil {
		t.Error(err)
	}
}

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
	defer closeKafka(t, r)
	if r.Config().Partition != 0 {
		t.Fatal("zero partition lost")
	}
}

func TestIntegration(t *testing.T) {
	addr := os.Getenv("GOBASE_KAFKA_ADDR")
	if addr == "" {
		t.Skip("set GOBASE_KAFKA_ADDR for a disposable broker")
	}
	t.Run("Rebalance", func(t *testing.T) { testRebalance(t, addr) })
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	c, _ := integrationTopic(t, ctx, addr, 1)
	w, err := NewWriter(WriterConfig{Config: c, RequiredAcks: new(kafka.RequireAll), BatchSize: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer closeKafka(t, w)
	if err = w.WriteMessages(ctx, kafka.Message{Value: []byte("first")}); err != nil {
		t.Fatal(err)
	}
	completed := make(chan error, 1)
	async, err := NewWriter(WriterConfig{Config: c, RequiredAcks: new(kafka.RequireOne), BatchSize: 1, Async: true, Completion: func(_ []kafka.Message, e error) { completed <- e }})
	if err != nil {
		t.Fatal(err)
	}
	defer closeKafka(t, async)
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
	defer closeKafka(t, r)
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
	defer closeKafka(t, group)
	m, err := group.FetchMessage(ctx)
	if err != nil || string(m.Value) != "first" {
		t.Fatal("group", err)
	}
	if err = group.CommitMessages(ctx, m); err != nil {
		t.Fatal(err)
	}
}

func ExampleNewWriter() {
	w, err := NewWriter(WriterConfig{
		Config:       Config{Topic: "items", Timeout: time.Second, Brokers: []string{"127.0.0.1:9092"}},
		RequiredAcks: new(kafka.RequireAll),
		Balancer:     &kafka.Hash{},
	})
	if err != nil {
		panic(err)
	}
	fmt.Println(w.Close())
	// Output: <nil>
}

func integrationTopic(t *testing.T, ctx context.Context, addr string, partitions int) (Config, *kafka.Client) {
	t.Helper()
	c := Config{Brokers: []string{addr}, Topic: "gobase-test-" + rand.Text(), Timeout: 5 * time.Second}
	transport := &kafka.Transport{DialTimeout: c.Timeout}
	t.Cleanup(transport.CloseIdleConnections)
	admin := &kafka.Client{Addr: kafka.TCP(addr), Transport: transport, Timeout: c.Timeout}
	created, err := admin.CreateTopics(ctx, &kafka.CreateTopicsRequest{Topics: []kafka.TopicConfig{{Topic: c.Topic, NumPartitions: partitions, ReplicationFactor: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := created.Errors[c.Topic]; err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		res, err := admin.DeleteTopics(cleanup, &kafka.DeleteTopicsRequest{Topics: []string{c.Topic}})
		if err != nil {
			t.Error(err)
		} else if res.Errors[c.Topic] != nil {
			t.Error(res.Errors[c.Topic])
		}
	})
	return c, admin
}

// Publish only after the broker confirms the assignment, so queued messages
// from a previous generation cannot masquerade as a successful handoff.
func testRebalance(t *testing.T, addr string) {
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	c, admin := integrationTopic(t, ctx, addr, 2)
	w, err := NewWriter(WriterConfig{Config: c, RequiredAcks: new(kafka.RequireAll), BatchSize: 1, Balancer: &kafka.RoundRobin{}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeKafka(t, w)
	group := "gobase-group-" + rand.Text()
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		res, err := admin.DeleteGroups(cleanup, &kafka.DeleteGroupsRequest{GroupIDs: []string{group}})
		if err != nil {
			t.Error(err)
		} else if res.Errors[group] != nil {
			t.Error(res.Errors[group])
		}
	}()
	reader := func() *kafka.Reader {
		t.Helper()
		r, err := NewReader(ReaderConfig{Config: c, GroupID: group, MaxWait: 100 * time.Millisecond})
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	// RoundRobin writes one record to each partition. Check offsets across
	// generations to catch either replay of a committed record or data loss.
	deliver := func(phase string, offset int64, readers ...*kafka.Reader) {
		t.Helper()
		msg := kafka.Message{Value: []byte(phase)}
		if err := w.WriteMessages(ctx, msg, msg); err != nil {
			t.Fatal(phase, err)
		}
		var seen [2]bool
		for _, r := range readers {
			m, err := r.FetchMessage(ctx)
			if err != nil {
				t.Fatal(phase, err)
			}
			if m.Topic != c.Topic || m.Partition < 0 || m.Partition >= len(seen) || seen[m.Partition] || m.Offset != offset || string(m.Value) != phase {
				t.Fatalf("%s: unexpected partition %d offset %d value %q", phase, m.Partition, m.Offset, m.Value)
			}
			seen[m.Partition] = true
			if err := r.CommitMessages(ctx, m); err != nil {
				t.Fatal(phase, err)
			}
		}
	}
	first := reader()
	defer closeKafka(t, first)
	deliver("initial", 0, first, first)
	func() {
		second := reader()
		defer closeKafka(t, second)
		waitForAssignment(t, ctx, admin, group, c.Topic, 2)
		deliver("joined", 1, first, second)
	}()
	waitForAssignment(t, ctx, admin, group, c.Topic, 1)
	deliver("takeover", 2, first, first)
}

func waitForAssignment(t *testing.T, ctx context.Context, admin *kafka.Client, group, topic string, members int) {
	t.Helper()
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for {
		resp, err := admin.DescribeGroups(ctx, &kafka.DescribeGroupsRequest{GroupIDs: []string{group}})
		if err != nil {
			t.Fatal(err)
		}
		if len(resp.Groups) != 1 {
			t.Fatal("missing consumer group")
		}
		g := resp.Groups[0]
		if g.Error != nil {
			t.Fatal(g.Error)
		}
		if g.GroupState == "Stable" && len(g.Members) == members {
			for _, member := range g.Members {
				a := member.MemberAssignments.Topics
				if len(a) != 1 || a[0].Topic != topic || len(a[0].Partitions) != 2/members {
					t.Fatal("unexpected assignment", a)
				}
			}
			return
		}
		select {
		case <-ticker.C:
		case <-ctx.Done():
			t.Fatalf("waiting for %d members: %s with %d members: %v", members, g.GroupState, len(g.Members), ctx.Err())
		}
	}
}
