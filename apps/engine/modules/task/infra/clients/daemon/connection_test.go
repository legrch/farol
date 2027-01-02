//go:build darwin || linux

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	catalogueclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/catalogue"
	"github.com/legrch/farol/tests/support/standin"
)

// TestStandInProxy is the entry point invoked by the fixture executable.
func TestStandInProxy(t *testing.T) { standin.Proxy(t) }

type running struct {
	*standin.Running
	connections *Connections
}

func run(t *testing.T, proxy string) *running {
	t.Helper()
	server := standin.New(t)
	r := &running{
		Running:     server,
		connections: NewConnections(filepath.Join(server.Root, "scratch")),
	}
	server.Start(proxy)
	return r
}

func (r *running) attach() clientport.CodexConnection {
	r.T.Helper()
	attached, err := r.connections.Attach(context.Background(), r.Host)
	if err != nil {
		r.T.Fatal("attach: ", err)
	}
	r.T.Cleanup(func() { _ = attached.Close() })
	return attached
}

// clean fails while a proxy that was started is alive, or its folder is there.
func (r *running) clean() {
	r.T.Helper()
	raw, err := os.ReadFile(r.Host.Executable + ".started")
	if err != nil {
		r.T.Error("nothing was started: ", err)
	}
	for _, line := range strings.Fields(string(raw)) {
		process, _ := strconv.Atoi(line)
		if err := syscall.Kill(process, 0); !errors.Is(err, syscall.ESRCH) {
			r.T.Error("the proxy is still there: ", process, err)
		}
	}
	if names, _ := os.ReadDir(r.connections.scratch); len(names) != 0 {
		r.T.Error("left in the scratch root: ", names)
	}
}

func refusal(err error) domain.CodexFailure {
	var failed *domain.CodexFailure
	if !errors.As(err, &failed) {
		return domain.CodexFailure{Code: fmt.Sprint("another error: ", err)}
	}
	return *failed
}

func TestConnectionReadsTheProjectList(t *testing.T) {
	t.Setenv("CODEX_HOME", "/private/profile")
	r := run(t, "")
	r.Said["project/list"] = func(params map[string]any) any {
		if params["limit"] != float64(catalogueclient.PageSize) {
			t.Error("limit ", params["limit"])
		}
		if params["cursor"] == nil {
			return standin.Result(map[string]any{
				"data": []any{map[string]any{
					"id":    "one",
					"roots": []any{map[string]any{"path": "/a"}},
				}},
				"nextCursor": "2",
			})
		}
		return standin.Result(map[string]any{
			"data":       []any{map[string]any{"id": "two", "roots": []any{}}},
			"nextCursor": nil,
		})
	}
	attached := r.attach()
	projects, err := attached.Projects(context.Background())
	if err != nil || !reflect.DeepEqual(projects, []codex.Project{{ID: "one", Roots: []string{"/a"}}, {ID: "two"}}) {
		t.Error(projects, err)
	}
	if err := attached.Same(context.Background()); err != nil {
		t.Error("the same host: ", err)
	}
	if err := attached.Close(); err != nil || attached.Close() != nil {
		t.Error("close: ", err)
	}
	r.clean()
	if got := r.Seen(); got != "initialize initialized project/list project/list" {
		t.Error("asked ", got)
	}
	environment, _ := os.ReadFile(r.Host.Executable + ".environment")
	if strings.Contains(string(environment), "CODEX_HOME") || !strings.Contains(string(environment), "HOME="+r.Root+"/scratch/probe-route-") {
		t.Errorf("the proxy inherited an environment: %s", environment)
	}
}

// bytes makes the executable these bytes and nothing else.
func (r *running) bytes(text string) {
	r.T.Helper()
	if err := os.WriteFile(r.Host.Executable, []byte(text), 0o700); err != nil {
		r.T.Fatal(err)
	}
	sum := sha256.Sum256([]byte(text))
	r.Host.SHA256 = hex.EncodeToString(sum[:])
}

func TestConnectionLeavesTheOwnersQuestionsAlone(t *testing.T) {
	r := run(t, "")
	r.Said["project/list"] = func(map[string]any) any {
		return []map[string]any{{
			"id":     "ask-1",
			"method": "execCommandApproval",
			"params": map[string]any{},
		}, {
			"id":     7,
			"method": "account/refresh",
			"params": map[string]any{},
		},
			{
				"method": "turn/started",
				"params": map[string]any{},
			}, {"result": map[string]any{
				"data": []any{map[string]any{
					"id":    "one",
					"roots": []any{},
				}},
				"nextCursor": nil,
			}}}
	}
	if _, err := r.attach().Projects(context.Background()); err != nil {
		t.Fatal(err)
	}
	for end := time.Now().Add(5 * time.Second); !strings.Contains(r.Seen(), "-32601") && time.Now().Before(end); {
		time.Sleep(5 * time.Millisecond)
	}
	if got := r.Seen(); strings.Count(got, "-32601") != 1 {
		t.Error("answered ", got)
	}
}
