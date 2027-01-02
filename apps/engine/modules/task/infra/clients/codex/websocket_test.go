package codex

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"net"
	"strings"
	"testing"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

type memoryStream struct {
	io.Reader
	writer bytes.Buffer
}

func (s *memoryStream) Write(b []byte) (int, error) { return s.writer.Write(b) }
func (*memoryStream) Close() error                  { return nil }
func TestSourceOnlyFragmentedWebSocketAndInvalidFrames(t *testing.T) {
	valid := []byte{0x01, 2, 'h', 'i', 0x80, 1, '!'}
	s := &memoryStream{Reader: bytes.NewReader(valid)}
	message, err := newWebsocket(s).receive()
	if err != nil || string(message) != "hi!" {
		t.Fatalf("fragmentation: %q %v", message, err)
	}
	oversized := []byte{0x81, 127}
	oversized = binary.BigEndian.AppendUint64(oversized, maxMessageBytes+1)
	for name, raw := range map[string][]byte{
		"masked-server":       {0x81, 0x80},
		"binary":              {0x82, 0},
		"reserved":            {0xc1, 0},
		"bad-continuation":    {0x80, 0},
		"nonminimal-length":   {0x81, 126, 0, 1},
		"oversized":           oversized,
		"bad-utf8":            {0x81, 1, 255},
		"fragmented-control":  {0x09, 0},
		"interleaved-message": {0x01, 1, 'x', 0x81, 1, 'y'},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := newWebsocket(&memoryStream{Reader: bytes.NewReader(raw)}).receive(); err == nil {
				t.Fatal("invalid frame accepted")
			}
		})
	}
}

// Only a message over the bound is told apart from other broken frames. A ping
// between the fragments of one that is within it adds nothing to its size.
func TestSourceOnlyWebSocketTellsAMessageOverTheBound(t *testing.T) {
	over := binary.BigEndian.AppendUint64([]byte{0x81, 127}, maxMessageBytes+1)
	if _, err := newWebsocket(&memoryStream{Reader: bytes.NewReader(over)}).receive(); !errors.Is(err, errOversize) || !errors.Is(err, errProtocol) {
		t.Fatal("over the bound", err)
	}
	if _, err := newWebsocket(&memoryStream{Reader: bytes.NewReader([]byte{0x82, 0})}).receive(); errors.Is(err, errOversize) {
		t.Fatal("a binary frame", err)
	}
	// Its beginning is kept, across fragments too, and no more of it.
	long := strings.Repeat("x", maxMessageBytes+1)
	for name, first := range map[string]int{
		"whole":            0,
		"a short fragment": 5,
		"a long fragment":  2 * headBytes,
	} {
		var frames bytes.Buffer
		if first > 0 {
			if first < 126 {
				frames.Write([]byte{0x01, byte(first)})
			} else {
				frames.Write(binary.BigEndian.AppendUint16([]byte{0x01, 126}, uint16(first)))
			}
			frames.WriteString(long[:first])
			frames.Write(binary.BigEndian.AppendUint64([]byte{0x80, 127}, uint64(len(long)-first)))
			frames.WriteString(long[first:])
		} else if err := fixtureSend(&frames, 1, []byte(long)); err != nil {
			t.Fatal(err)
		}
		_, err := newWebsocket(&memoryStream{Reader: &frames}).receive()
		var told oversize
		if !errors.As(err, &told) || !errors.Is(err, errOversize) || string(told.head) != long[:headBytes] {
			t.Fatal(name, len(told.head), err)
		}
	}
	var frames bytes.Buffer
	whole := binary.BigEndian.AppendUint64([]byte{0x01, 127}, maxMessageBytes)
	frames.Write(append(whole, bytes.Repeat([]byte("x"), maxMessageBytes)...))
	frames.Write([]byte{0x89, 1, 'p', 0x80, 0})
	got, err := newWebsocket(&memoryStream{Reader: bytes.NewReader(frames.Bytes())}).receive()
	if err != nil || len(got) != maxMessageBytes {
		t.Fatal("a ping inside the largest message", len(got), err)
	}
}

// These cases exercise bytes over in-memory streams, not a native Codex route.
func TestSourceOnlyWebSocketPayloadLengthBoundaries(t *testing.T) {
	for _, tc := range []struct {
		size   int
		marker byte
	}{
		{125, 125}, {126, 126}, {127, 126}, {128, 126}, {65535, 126}, {65536, 127},
	} {
		t.Run(fmt.Sprint(tc.size), func(t *testing.T) {
			payload := bytes.Repeat([]byte("x"), tc.size)
			var frames bytes.Buffer
			if err := fixtureSend(&frames, 1, payload); err != nil {
				t.Fatal(err)
			}
			if frames.Bytes()[1] != tc.marker {
				t.Fatal("fixture did not encode the selected length marker")
			}
			if err := fixtureSend(&frames, 1, []byte("next")); err != nil {
				t.Fatal(err)
			}
			ws := newWebsocket(&memoryStream{Reader: bytes.NewReader(frames.Bytes())})
			got, err := ws.receive()
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("payload length %d: received %d bytes, error %v", tc.size, len(got), err)
			}
			got, err = ws.receive()
			if err != nil || string(got) != "next" {
				t.Fatalf("next frame consumed by previous length: %q %v", got, err)
			}

			out := &memoryStream{Reader: bytes.NewReader(nil)}
			if err := newWebsocket(out).send(1, payload); err != nil {
				t.Fatal(err)
			}
			if out.writer.Bytes()[1] != tc.marker|0x80 {
				t.Fatal("client length marker or mask bit differs")
			}
			r := bytes.NewReader(out.writer.Bytes())
			op, got, err := fixtureRead(r)
			if err != nil || op != 1 || !bytes.Equal(got, payload) || r.Len() != 0 {
				t.Fatalf("masked client frame: opcode=%d bytes=%d trailing=%d error=%v", op, len(got), r.Len(), err)
			}
		})
	}
}

func TestSourceOnlyWebSocketLengthEncodingFailures(t *testing.T) {
	cases := map[string][]byte{
		"truncated-header": {0x81},
		"truncated-16":     {0x81, 126, 0},
		"truncated-64":     {0x81, 127, 0, 0, 0, 0, 0, 0, 1},
		"control-extended": {0x89, 126, 0, 126},
	}
	for _, size := range []uint16{0, 1, 125} {
		cases[fmt.Sprintf("noncanonical-16-%d", size)] = binary.BigEndian.AppendUint16([]byte{0x81, 126}, size)
	}
	for _, size := range []uint64{0, 125, 126, 127, 65535, 1 << 63, maxMessageBytes + 1} {
		cases[fmt.Sprintf("invalid-64-%d", size)] = binary.BigEndian.AppendUint64([]byte{0x81, 127}, size)
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := newWebsocket(&memoryStream{Reader: bytes.NewReader(raw)}).receive()
			if err == nil || got != nil {
				t.Fatalf("invalid frame returned a message: %q %v", got, err)
			}
			if strings.HasPrefix(name, "noncanonical-") || strings.HasPrefix(name, "invalid-") || name == "control-extended" {
				if err.Error() != "CODEX_PROXY_PROTOCOL_INVALID" {
					t.Fatal("invalid length was not rejected before reading a payload", err)
				}
			}
		})
	}
	for _, size := range []int{125, 126, 127, 128, 65535, 65536} {
		t.Run(fmt.Sprintf("truncated-payload-%d", size), func(t *testing.T) {
			var encoded bytes.Buffer
			if err := fixtureSend(&encoded, 1, bytes.Repeat([]byte("x"), size)); err != nil {
				t.Fatal(err)
			}
			raw := encoded.Bytes()
			got, err := newWebsocket(&memoryStream{Reader: bytes.NewReader(raw[:len(raw)-1])}).receive()
			if !errors.Is(err, io.ErrUnexpectedEOF) || got != nil {
				t.Fatalf("truncated payload produced a message: bytes=%d error=%v", len(got), err)
			}
		})
	}
}

func TestSourceOnlyWebSocketPostEffectReadFailureNeverResends(t *testing.T) {
	for name, raw := range map[string][]byte{
		"noncanonical-16": {0x81, 126, 0, 125},
		"truncated-64":    {0x81, 127, 0, 0, 0},
	} {
		t.Run(name, func(t *testing.T) {
			c, f := newFixture(t)
			f.beforeReply = func(q fixtureRequest, conn net.Conn, _ *bufio.Reader) error {
				if q.method != "turn/start" {
					return nil
				}
				if err := writeAll(conn, raw); err != nil {
					return err
				}
				return errors.New("source-only post-effect reply failure")
			}
			d := dispatch(c.selection, "post-effect-frame-failure")
			r, err := c.Create(context.Background(), d, func(task.Reference) error { return nil })
			if err != nil || r.State != task.Uncertain || r.Reference != (task.Reference{ThreadID: "thread-exact"}) {
				t.Fatalf("failed acknowledgement misclassified: %+v %v", r, err)
			}
			for _, id := range []string{"post-effect-frame-failure", "other-after-frame-failure"} {
				again, err := c.Create(context.Background(), dispatch(c.selection, id), func(task.Reference) error { t.Fatal("late effect callback"); return nil })
				if err != nil || again.State != task.Uncertain {
					t.Fatalf("read failure enabled dispatch: %+v %v", again, err)
				}
			}
			if _, err := c.Supports(context.Background(), c.selection.Binding); !errors.Is(err, domain.ErrUnavailable) {
				t.Fatal("connection failure did not fence capability", err)
			}
			if _, err := c.Observe(context.Background(), clientport.ObserveParams{
				Binding: c.selection.Binding,
				At:      completeRef(),
			}); !errors.Is(err, domain.ErrUnknown) {
				t.Fatal("connection failure produced observation", err)
			}
			if f.launches.Load() != 1 || len(f.seen("thread/start")) != 1 || len(f.seen("turn/start")) != 1 || len(f.seen("thread/read")) != 0 {
				t.Fatal("post-effect read failure reopened a proxy or sent another effect")
			}
		})
	}
}

func TestHeaderTokenIsCommaSeparatedAndCaseInsensitive(t *testing.T) {
	if !headerToken("keep-alive, Upgrade", "upgrade") || !headerToken("UPGRADE", "Upgrade") {
		t.Fatal("token not found")
	}
	if headerToken("upgraded", "upgrade") || headerToken("", "upgrade") {
		t.Fatal("partial or empty header matched")
	}
}

func TestWriteAllWritesEverythingAndFailsOnShortWrite(t *testing.T) {
	var b bytes.Buffer
	if err := writeAll(&b, []byte("payload")); err != nil || b.String() != "payload" {
		t.Fatal("full write", err)
	}
	if err := writeAll(zeroWriter{}, []byte("x")); err == nil {
		t.Fatal("zero-byte write accepted")
	}
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }
