package websocket

import (
	"bufio"
	"bytes"
	"crypto/rand"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"io"
	"strings"
	"sync"
	"unicode/utf8"
)

// Oversize is that message with its first bytes, no more than headBytes of them:
// enough to tell what it answers, and nothing that is told or kept.
type Oversize struct {
	// Head contains the bounded start of the message.
	Head    []byte
	invalid error
}

// headBytes bounds the prefix retained for an oversized message.
const headBytes = 256

func (o Oversize) Error() string {
	return o.invalid.Error()
}

func (o Oversize) Unwrap() error { return o.invalid }

// Conn transports RFC 6455 messages over a single stream without compression.
type Conn struct {
	stream io.ReadWriteCloser
	reader *bufio.Reader
	// writes serializes complete frames, including the final pre-write check.
	writes  sync.Mutex
	invalid error
}

// MaxMessageBytes limits a message across all its fragments.
const MaxMessageBytes = 8 * 1024 * 1024

// New uses invalid for all malformed handshakes and frames.
func New(stream io.ReadWriteCloser, invalid error) *Conn {
	return &Conn{
		stream:  stream,
		invalid: invalid,
		reader:  bufio.NewReaderSize(stream, 4096),
	}
}

// Handshake negotiates an upgrade over the existing stream.
func (w *Conn) Handshake(path, host string) error {
	keyBytes := make([]byte, 16)
	if _, err := rand.Read(keyBytes); err != nil {
		return w.invalid
	}
	key := base64.StdEncoding.EncodeToString(keyBytes)
	request := "GET " + path + " HTTP/1.1\r\nHost: " + host + "\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Key: " + key + "\r\nSec-WebSocket-Version: 13\r\n\r\n"
	if err := w.writeAll([]byte(request)); err != nil {
		return err
	}
	// Bound both individual lines and total headers; preserve buffered frame bytes.
	headers := map[string]string{}
	total := 0
	line, err := w.line(&total)
	if err != nil || line != "HTTP/1.1 101 Switching Protocols" {
		return w.invalid
	}
	for {
		line, err = w.line(&total)
		if err != nil {
			return err
		}
		if line == "" {
			break
		}
		name, val, ok := strings.Cut(line, ":")
		name = strings.ToLower(name)
		if !ok || name == "" || strings.ContainsAny(name, " \t") {
			return w.invalid
		}
		if _, duplicate := headers[name]; duplicate {
			return w.invalid
		}
		headers[name] = strings.TrimSpace(val)
	}
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	if !strings.EqualFold(headers["upgrade"], "websocket") || !headerToken(headers["connection"], "upgrade") || headers["sec-websocket-accept"] != base64.StdEncoding.EncodeToString(h[:]) || headers["sec-websocket-extensions"] != "" || headers["sec-websocket-protocol"] != "" {
		return w.invalid
	}
	return nil
}
func (w *Conn) line(total *int) (string, error) {
	b, err := w.reader.ReadSlice('\n')
	*total += len(b)
	if err != nil || *total > 16*1024 || len(b) < 2 || b[len(b)-2] != '\r' {
		return "", w.invalid
	}
	return string(b[:len(b)-2]), nil
}
func headerToken(s, token string) bool {
	for _, part := range strings.Split(s, ",") {
		if strings.EqualFold(strings.TrimSpace(part), token) {
			return true
		}
	}
	return false
}
func (w *Conn) writeAll(data []byte) error {
	for len(data) > 0 {
		n, err := w.stream.Write(data)
		if n < 0 || n > len(data) {
			return w.invalid
		}
		data = data[n:]
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
	}
	return nil
}

// Send writes one masked frame.
func (w *Conn) Send(op byte, data []byte) error {
	return w.SendChecked(op, data, nil)
}

// SendChecked checks permission after framing and before writing the first byte.
func (w *Conn) SendChecked(op byte, data []byte, beforeWrite func() error) error {
	if len(data) > MaxMessageBytes || op >= 8 && len(data) > 125 {
		return w.invalid
	}
	w.writes.Lock()
	defer w.writes.Unlock()
	head := []byte{0x80 | op, 0x80}
	if len(data) < 126 {
		head[1] |= byte(len(data))
	} else if len(data) <= 65535 {
		head[1] |= 126
		head = binary.BigEndian.AppendUint16(head, uint16(len(data)))
	} else {
		head[1] |= 127
		head = binary.BigEndian.AppendUint64(head, uint64(len(data)))
	}
	mask := make([]byte, 4)
	if _, err := rand.Read(mask); err != nil {
		return w.invalid
	}
	head = append(head, mask...)
	frame := make([]byte, len(head)+len(data))
	copy(frame, head)
	for i, b := range data {
		frame[len(head)+i] = b ^ mask[i%4]
	}
	// Serialization, mask construction and send-lock waiting are complete.
	// The authority callback returns before provider IO starts; it must not
	// execute this write inside a neighbor owner's WithCurrent callback.
	if beforeWrite != nil {
		if err := beforeWrite(); err != nil {
			return err
		}
	}
	return w.writeAll(frame)
}

// Receive assembles one text message and reports closed for a close frame.
func (w *Conn) Receive(closed error) ([]byte, error) {
	var message bytes.Buffer
	fragmented := false
	for {
		var head [2]byte
		if _, err := io.ReadFull(w.reader, head[:]); err != nil {
			return nil, err
		}
		fin := head[0]&0x80 != 0
		op := head[0] & 15
		if head[0]&0x70 != 0 || head[1]&0x80 != 0 {
			return nil, w.invalid
		}
		size := uint64(head[1] & 127)
		if size == 126 {
			var n [2]byte
			if _, err := io.ReadFull(w.reader, n[:]); err != nil {
				return nil, err
			}
			size = uint64(binary.BigEndian.Uint16(n[:]))
			if size < 126 {
				return nil, w.invalid
			}
		} else if size == 127 {
			var n [8]byte
			if _, err := io.ReadFull(w.reader, n[:]); err != nil {
				return nil, err
			}
			size = binary.BigEndian.Uint64(n[:])
			if size <= 65535 {
				return nil, w.invalid
			}
		}
		if op >= 8 && (!fin || size > 125) {
			return nil, w.invalid
		}
		if size > MaxMessageBytes || op < 8 && size+uint64(message.Len()) > MaxMessageBytes {
			if (op == 1) == fragmented || op > 1 {
				return nil, w.invalid
			}
			// What comes of its beginning is enough: a stream that ends before that
			// leaves a head that answers nothing.
			head := make([]byte, min(size, uint64(max(0, headBytes-message.Len()))))
			n, _ := io.ReadFull(w.reader, head)
			message.Write(head[:n])
			return nil, Oversize{
				Head:    message.Bytes()[:min(message.Len(), headBytes)],
				invalid: w.invalid,
			}
		}
		data := make([]byte, int(size))
		if _, err := io.ReadFull(w.reader, data); err != nil {
			return nil, err
		}
		switch op {
		case 1:
			if fragmented {
				return nil, w.invalid
			}
			fragmented = !fin
			message.Write(data)
		case 0:
			if !fragmented {
				return nil, w.invalid
			}
			message.Write(data)
			fragmented = !fin
		case 8:
			return nil, closed
		case 9:
			if err := w.Send(10, data); err != nil {
				return nil, err
			}
			continue
		case 10:
			continue
		default:
			return nil, w.invalid
		}
		if message.Len() > MaxMessageBytes {
			return nil, w.invalid
		}
		if fin {
			raw := message.Bytes()
			if !utf8.Valid(raw) {
				return nil, w.invalid
			}
			return raw, nil
		}
	}
}
