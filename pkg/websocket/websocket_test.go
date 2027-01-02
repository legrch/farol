package websocket

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/legrch/farol/tests/support/frame"
)

var errProtocol = errors.New("invalid frame")

type memoryStream struct {
	io.Reader
	writer bytes.Buffer
}

func (s *memoryStream) Write(b []byte) (int, error) { return s.writer.Write(b) }
func (*memoryStream) Close() error                  { return nil }
func TestSourceOnlyFragmentedWebSocketAndInvalidFrames(t *testing.T) {
	valid := []byte{0x01, 2, 'h', 'i', 0x80, 1, '!'}
	s := &memoryStream{Reader: bytes.NewReader(valid)}
	message, err := New(s, errProtocol).Receive(io.EOF)
	if err != nil || string(message) != "hi!" {
		t.Fatalf("fragmentation: %q %v", message, err)
	}
	oversized := []byte{0x81, 127}
	oversized = binary.BigEndian.AppendUint64(oversized, MaxMessageBytes+1)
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
			if _, err := New(&memoryStream{Reader: bytes.NewReader(raw)}, errProtocol).Receive(io.EOF); err == nil {
				t.Fatal("invalid frame accepted")
			}
		})
	}
}

// Only a message over the bound is told apart from other broken frames. A ping
// between the fragments of one that is within it adds nothing to its size.
func TestSourceOnlyWebSocketTellsAMessageOverTheBound(t *testing.T) {
	over := binary.BigEndian.AppendUint64([]byte{0x81, 127}, MaxMessageBytes+1)
	if _, err := New(&memoryStream{Reader: bytes.NewReader(over)}, errProtocol).Receive(io.EOF); !errors.As(err, new(Oversize)) || !errors.Is(err, errProtocol) {
		t.Fatal("over the bound", err)
	}
	if _, err := New(&memoryStream{Reader: bytes.NewReader([]byte{0x82, 0})}, errProtocol).Receive(io.EOF); errors.As(err, new(Oversize)) {
		t.Fatal("a binary frame", err)
	}
	// Its beginning is kept, across fragments too, and no more of it.
	long := strings.Repeat("x", MaxMessageBytes+1)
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
		} else if err := frame.Send(&frames, 1, []byte(long)); err != nil {
			t.Fatal(err)
		}
		_, err := New(&memoryStream{Reader: &frames}, errProtocol).Receive(io.EOF)
		var told Oversize
		if !errors.As(err, &told) || !errors.Is(err, errProtocol) || string(told.Head) != long[:headBytes] {
			t.Fatal(name, len(told.Head), err)
		}
	}
	var frames bytes.Buffer
	whole := binary.BigEndian.AppendUint64([]byte{0x01, 127}, MaxMessageBytes)
	frames.Write(append(whole, bytes.Repeat([]byte("x"), MaxMessageBytes)...))
	frames.Write([]byte{0x89, 1, 'p', 0x80, 0})
	got, err := New(&memoryStream{Reader: bytes.NewReader(frames.Bytes())}, errProtocol).Receive(io.EOF)
	if err != nil || len(got) != MaxMessageBytes {
		t.Fatal("a ping inside the largest message", len(got), err)
	}
}

// These cases exercise bytes over in-memory streams, not a native route.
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
			if err := frame.Send(&frames, 1, payload); err != nil {
				t.Fatal(err)
			}
			if frames.Bytes()[1] != tc.marker {
				t.Fatal("fixture did not encode the selected length marker")
			}
			if err := frame.Send(&frames, 1, []byte("next")); err != nil {
				t.Fatal(err)
			}
			ws := New(&memoryStream{Reader: bytes.NewReader(frames.Bytes())}, errProtocol)
			got, err := ws.Receive(io.EOF)
			if err != nil || !bytes.Equal(got, payload) {
				t.Fatalf("payload length %d: received %d bytes, error %v", tc.size, len(got), err)
			}
			got, err = ws.Receive(io.EOF)
			if err != nil || string(got) != "next" {
				t.Fatalf("next frame consumed by previous length: %q %v", got, err)
			}

			out := &memoryStream{Reader: bytes.NewReader(nil)}
			if err := New(out, errProtocol).Send(1, payload); err != nil {
				t.Fatal(err)
			}
			if out.writer.Bytes()[1] != tc.marker|0x80 {
				t.Fatal("client length marker or mask bit differs")
			}
			r := bytes.NewReader(out.writer.Bytes())
			op, got, err := frame.Read(r, MaxMessageBytes)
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
	for _, size := range []uint64{0, 125, 126, 127, 65535, 1 << 63, MaxMessageBytes + 1} {
		cases[fmt.Sprintf("invalid-64-%d", size)] = binary.BigEndian.AppendUint64([]byte{0x81, 127}, size)
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) {
			got, err := New(&memoryStream{Reader: bytes.NewReader(raw)}, errProtocol).Receive(io.EOF)
			if err == nil || got != nil {
				t.Fatalf("invalid frame returned a message: %q %v", got, err)
			}
			if strings.HasPrefix(name, "noncanonical-") || strings.HasPrefix(name, "invalid-") || name == "control-extended" {
				if err.Error() != errProtocol.Error() {
					t.Fatal("invalid length was not rejected before reading a payload", err)
				}
			}
		})
	}
	for _, size := range []int{125, 126, 127, 128, 65535, 65536} {
		t.Run(fmt.Sprintf("truncated-payload-%d", size), func(t *testing.T) {
			var encoded bytes.Buffer
			if err := frame.Send(&encoded, 1, bytes.Repeat([]byte("x"), size)); err != nil {
				t.Fatal(err)
			}
			raw := encoded.Bytes()
			got, err := New(&memoryStream{Reader: bytes.NewReader(raw[:len(raw)-1])}, errProtocol).Receive(io.EOF)
			if !errors.Is(err, io.ErrUnexpectedEOF) || got != nil {
				t.Fatalf("truncated payload produced a message: bytes=%d error=%v", len(got), err)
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
	b := &memoryStream{}
	if err := New(b, errProtocol).writeAll([]byte("payload")); err != nil || b.writer.String() != "payload" {
		t.Fatal("full write", err)
	}
	if err := New(zeroWriter{}, errProtocol).writeAll([]byte("x")); err == nil {
		t.Fatal("zero-byte write accepted")
	}
}

type zeroWriter struct{}

func (zeroWriter) Write([]byte) (int, error) { return 0, nil }

func (zeroWriter) Read([]byte) (int, error) { return 0, io.EOF }
func (zeroWriter) Close() error             { return nil }
