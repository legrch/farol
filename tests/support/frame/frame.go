package frame

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"strings"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

// Upgrade completes the server side of an upgrade, optionally with a wrong key.
func Upgrade(w io.Writer, r *bufio.Reader, bad bool) error {
	line, err := r.ReadString('\n')
	if err != nil || line != "GET /rpc HTTP/1.1\r\n" {
		return fmt.Errorf("bad fixture upgrade")
	}
	key := ""
	for {
		line, err = r.ReadString('\n')
		if err != nil {
			return err
		}
		if line == "\r\n" {
			break
		}
		if strings.HasPrefix(line, "Sec-WebSocket-Key: ") {
			key = strings.TrimSpace(strings.TrimPrefix(line, "Sec-WebSocket-Key: "))
		}
	}
	h := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
	accept := base64.StdEncoding.EncodeToString(h[:])
	if bad {
		accept = "invalid"
	}
	return WriteAll(w, []byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+accept+"\r\n\r\n"))
}

// Read unmasks one final client frame within the given byte limit.
func Read(r io.Reader, limit uint64) (byte, []byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return 0, nil, err
	}
	if h[0]&0x80 == 0 || h[1]&0x80 == 0 {
		return 0, nil, fmt.Errorf("unmasked/non-final client frame")
	}
	size := uint64(h[1] & 127)
	if size == 126 {
		var n [2]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return 0, nil, err
		}
		size = uint64(binary.BigEndian.Uint16(n[:]))
	} else if size == 127 {
		var n [8]byte
		if _, err := io.ReadFull(r, n[:]); err != nil {
			return 0, nil, err
		}
		size = binary.BigEndian.Uint64(n[:])
	}
	if size > limit {
		return 0, nil, fmt.Errorf("oversized fixture request")
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return 0, nil, err
	}
	raw := make([]byte, int(size))
	if _, err := io.ReadFull(r, raw); err != nil {
		return 0, nil, err
	}
	for i := range raw {
		raw[i] ^= mask[i%4]
	}
	return h[0] & 15, raw, nil
}

// Send writes one unmasked server frame.
func Send(w io.Writer, op byte, raw []byte) error {
	h := []byte{0x80 | op, 0}
	if len(raw) < 126 {
		h[1] = byte(len(raw))
	} else if len(raw) <= 65535 {
		h[1] = 126
		h = binary.BigEndian.AppendUint16(h, uint16(len(raw)))
	} else {
		h[1] = 127
		h = binary.BigEndian.AppendUint64(h, uint64(len(raw)))
	}
	return WriteAll(w, append(h, raw...))
}

// WriteAll sends the entire buffer, rejecting a writer that makes no progress.
func WriteAll(dst io.Writer, data []byte) error {
	for len(data) > 0 {
		n, err := dst.Write(data)
		if n < 0 || n > len(data) {
			return domain.ErrProxyProtocol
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
