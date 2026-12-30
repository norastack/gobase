package mongoclient

import (
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	wm "go.mongodb.org/mongo-driver/v2/x/mongo/driver/wiremessage"
)

// Exercise the real driver's single-server selection, including a successful
// ping when the MongoDB handshake describes a secondary.
func TestDirectRole(t *testing.T) {
	for _, tc := range []struct {
		role        string
		wantSuccess bool
	}{
		{"secondary", false}, {"primary", true}, {"standalone", true},
		{"missing role", false}, {"hello denied", false}, {"read only", false},
		{"legacy", true}, {"legacy secondary", false},
	} {
		t.Run(tc.role, func(t *testing.T) {
			l, err := net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			addr := l.Addr().String()
			var wg sync.WaitGroup
			defer func() { _ = l.Close(); wg.Wait() }()
			wg.Go(func() {
				for {
					conn, err := l.Accept()
					if err != nil {
						return
					}
					wg.Go(func() { serveMongo(t, conn, addr, tc.role) })
				}
			})
			client, err := Open(t.Context(), Config{URI: "mongodb://" + addr + "/?directConnection=true", Timeout: 2 * time.Second, CleanupTimeout: time.Second})
			if client != nil {
				defer func() {
					if err := client.Disconnect(t.Context()); err != nil {
						t.Error(err)
					}
				}()
			}
			if tc.wantSuccess {
				if err != nil || client == nil {
					t.Fatal(err)
				}
			} else if client != nil || !errors.Is(err, ErrPing) || errors.Is(err, ErrCleanup) || strings.Contains(err.Error(), "SYNTHETIC") {
				t.Fatal("unexpected probe result", err)
			}
		})
	}
}

func serveMongo(t *testing.T, c net.Conn, addr, role string) {
	defer func() { _ = c.Close() }()
	if err := c.SetDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Error(err)
		return
	}
	secondary := role == "secondary" || role == "legacy secondary"
	handshake := bson.M{
		"ok": 1, "ismaster": !secondary, "isWritablePrimary": !secondary,
		"minWireVersion": 0, "maxWireVersion": 21, "maxBsonObjectSize": 16777216,
		"maxMessageSizeBytes": 48000000, "maxWriteBatchSize": 1000,
	}
	if role == "primary" || secondary {
		handshake["setName"] = "rs"
		handshake["secondary"] = secondary
		handshake["hosts"] = []string{addr}
		handshake["me"] = addr
	}
	for {
		var header [16]byte
		if _, err := io.ReadFull(c, header[:]); err != nil {
			return
		}
		size, id, _, op, _, ok := wm.ReadHeader(header[:])
		if !ok || size < 21 || size > 1<<20 {
			return
		}
		body := make([]byte, size-16)
		if _, err := io.ReadFull(c, body); err != nil {
			return
		}
		doc := handshake
		var reply []byte
		if op != wm.OpMsg {
			// The driver sends the initial handshake as a legacy OP_QUERY.
			reply = wm.AppendHeader(nil, 0, 1, id, wm.OpReply)
			reply = wm.AppendReplyFlags(reply, 0)
			reply = wm.AppendReplyCursorID(reply, 0)
			reply = wm.AppendReplyStartingFrom(reply, 0)
			reply = wm.AppendReplyNumberReturned(reply, 1)
		} else {
			command := bson.Raw(body[5:])
			switch {
			case command.Lookup("ping").Type != 0:
				doc = bson.M{"ok": 1}
			case command.Lookup("hello").Type != 0:
				switch role {
				case "read only":
					doc = bson.M{"ok": 1, "isWritablePrimary": true, "readOnly": true}
				case "legacy", "legacy secondary":
					doc = bson.M{"ok": 0, "code": 59, "errmsg": "no such command"}
				case "hello denied":
					doc = bson.M{"ok": 0, "code": 13, "errmsg": "SYNTHETIC"}
				case "missing role":
					doc = bson.M{"ok": 1}
				}
			}
			reply = wm.AppendHeader(nil, 0, 1, id, wm.OpMsg)
			reply = wm.AppendMsgFlags(reply, 0)
			reply = wm.AppendMsgSectionType(reply, 0)
		}
		data, err := bson.Marshal(doc)
		if err != nil {
			t.Error(err)
			return
		}
		reply = append(reply, data...)
		binary.LittleEndian.PutUint32(reply, uint32(len(reply)))
		if _, err = c.Write(reply); err != nil {
			return
		}
	}
}
