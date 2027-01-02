//go:build darwin || linux

package standin

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/pkg/websocket"
	"github.com/legrch/farol/tests/support/frame"
	"github.com/legrch/farol/tests/support/proxyfixture"
)

// StandIn identifies the socket used by a test proxy subprocess.
const StandIn = "FAROL_STAND_IN_PROXY_SOCKET"

// Running is a stand-in Codex: a socket that answers what a test says, and the
// executable whose proxy reaches it. No Codex and no network is involved.
type Running struct {
	// T owns the listener and subprocess cleanup.
	T *testing.T
	// Root contains the temporary executable and socket.
	Root string
	// Host points at the synthetic executable and socket.
	Host clientport.CodexHost

	// Listener can be closed to simulate a replacement server.
	Listener net.Listener
	mu       sync.Mutex
	asked    []string
	// Said answers a method: the members of a reply beside its ID, or raw bytes.
	Said map[string]func(params map[string]any) any
}

// New allocates a private folder for a test socket and executable.
func New(t *testing.T) *Running {
	t.Helper()
	root, err := os.MkdirTemp(proxyfixture.TemporaryRoot, "farol-catalogue-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	return &Running{
		T:    t,
		Root: root,
	}
}

// Start prepares the executable and listener for the selected proxy.
func (r *Running) Start(proxy string) {
	root := r.Root
	r.Host = clientport.CodexHost{
		Executable: filepath.Join(root, "codex"),
		Socket:     filepath.Join(root, "s"),
		Home:       "/fixture/home",
	}
	r.Said = map[string]func(map[string]any) any{
		"initialize": func(map[string]any) any { return Result(IdentityOf("/fixture/home", "unix", "macos", "stand-in")) },
	}
	r.write(proxy)
	r.Listen()
}

func (r *Running) write(proxy string) {
	r.T.Helper()
	if proxy == "" {
		binary, err := os.Executable()
		if err != nil {
			r.T.Fatal(err)
		}
		proxy = fmt.Sprintf(`exec /usr/bin/env %s="$4" '%s' -test.run='^TestStandInProxy$'`, StandIn, binary)
	}
	raw := []byte("#!/bin/sh\n" + `[ "$1 $2 $3" = "app-server proxy --sock" ] || exit 64` + "\n" + `echo $$ >> "$0.started"; echo "$4" > "$0.socket"; env > "$0.environment"` + "\n" + proxy + "\n")
	syscall.ForkLock.RLock()
	err := os.WriteFile(r.Host.Executable, raw, 0o700)
	syscall.ForkLock.RUnlock()
	if err != nil {
		r.T.Fatal(err)
	}
	sum := sha256.Sum256(raw)
	r.Host.SHA256 = hex.EncodeToString(sum[:])
}

// Listen starts accepting connections at the fixture socket.
func (r *Running) Listen() {
	r.T.Helper()
	Listener, err := net.Listen("unix", r.Host.Socket)
	if err != nil {
		r.T.Fatal(err)
	}
	if err := os.Chmod(r.Host.Socket, 0o700); err != nil {
		r.T.Fatal(err)
	}
	r.Listener = Listener
	r.T.Cleanup(func() { _ = Listener.Close() })
	go func() {
		for {
			stream, err := Listener.Accept()
			if err != nil {
				return
			}
			go r.serve(stream)
		}
	}()
}

func (r *Running) serve(stream net.Conn) {
	defer stream.Close()
	reader := bufio.NewReader(stream)
	if frame.Upgrade(stream, reader, false) != nil {
		return
	}
	for {
		_, raw, err := frame.Read(reader, websocket.MaxMessageBytes)
		if err != nil {
			return
		}
		var message struct {
			ID     json.RawMessage
			Method string
			Params map[string]any
			Error  json.RawMessage
		}
		if json.Unmarshal(raw, &message) != nil {
			return
		}
		r.mu.Lock()
		r.asked = append(r.asked, message.Method+string(message.Error))
		answer := r.Said[message.Method]
		r.mu.Unlock()
		if message.ID == nil || message.Method == "" {
			continue
		}
		if answer == nil {
			return
		}
		switch reply := answer(message.Params).(type) {
		case nil: // No answer at all.
		case []byte:
			_, _ = stream.Write(reply)
		case []map[string]any:
			for _, each := range reply {
				if _, own := each["id"]; !own && each["method"] == nil {
					each["id"] = message.ID
				}
				raw, _ := json.Marshal(each)
				_ = frame.Send(stream, 1, raw)
			}
		}
	}
}

// Seen lists requests in arrival order.
func (r *Running) Seen() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.asked, " ")
}

// Result makes a single successful reply.
func Result(value any) []map[string]any { return []map[string]any{{"result": value}} }

// IdentityOf gives the proxy a test identity for initialization.
func IdentityOf(home, family, system string, agent any) map[string]any {
	return map[string]any{
		"codexHome":      home,
		"platformFamily": family,
		"platformOs":     system,
		"userAgent":      agent,
	}
}

// Proxy joins the standard streams of the test subprocess to the
// stand-in socket.
func Proxy(t *testing.T) {
	socket := os.Getenv(StandIn)
	if socket == "" {
		t.Skip("run only by a script of these tests")
	}
	stream, err := net.Dial("unix", socket)
	if err != nil {
		os.Exit(69)
	}
	go func() { _, _ = io.Copy(stream, os.Stdin) }()
	_, _ = io.Copy(os.Stdout, stream)
	_ = os.Stdout.Close()
	time.Sleep(10 * time.Second)
	os.Exit(0)
}
