package codex

// Source-only peer over net.Pipe: no native socket, executable, account, provider,
// filesystem qualification or child-process cleanup evidence is produced here.

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	"github.com/legrch/farol/pkg/fields"
	"github.com/legrch/farol/pkg/websocket"
	"github.com/legrch/farol/tests/support/frame"
)

type fixtureRequest struct {
	id     json.RawMessage
	method string
	params map[string]json.RawMessage
}
type pipeFixture struct {
	valid        atomic.Bool
	launches     atomic.Int32
	checks       atomic.Int32
	closes       atomic.Int32
	mu           sync.Mutex
	requests     []fixtureRequest
	selection    selectionclient.Selection
	handle       func(fixtureRequest) (any, bool)
	beforeReply  func(fixtureRequest, net.Conn, *bufio.Reader) error
	badHandshake bool
	badID        string
	launchError  bool
	waitUnknown  bool
}
type pipeProcess struct {
	net.Conn
	fixture *pipeFixture
	done    chan struct{}
	once    sync.Once
}

func (p *pipeProcess) Close() error {
	var err error
	p.once.Do(func() { p.fixture.closes.Add(1); err = p.Conn.Close() })
	return err
}
func (p *pipeProcess) Wait(ctx context.Context) error {
	if p.fixture.waitUnknown {
		return domain.ErrUnknown
	}
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return domain.ErrUnknown
	}
}
func (f *pipeFixture) Verify(ctx context.Context, s selectionclient.Selection) error {
	f.checks.Add(1)
	if !f.valid.Load() || s != f.selection || ctx.Err() != nil {
		return domain.ErrIdentity
	}
	return nil
}
func (f *pipeFixture) Launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	f.launches.Add(1)
	if f.launchError {
		return nil, domain.ErrUnavailable
	}
	c, server := net.Pipe()
	p := &pipeProcess{
		Conn:    c,
		fixture: f,
		done:    make(chan struct{}),
	}
	go func() {
		defer close(p.done)
		defer server.Close()
		reader := bufio.NewReader(server)
		if frame.Upgrade(server, reader, f.badHandshake) != nil {
			return
		}
		for {
			op, raw, err := frame.Read(reader, websocket.MaxMessageBytes)
			if err != nil {
				return
			}
			if op != 1 {
				return
			}
			m, err := fields.Parse(raw)
			if err != nil {
				return
			}
			method, ok := fields.Text(m, "method")
			if !ok {
				return
			}
			if method == "initialized" {
				continue
			}
			params, ok := fields.Object(m, "params")
			if !ok {
				return
			}
			request := fixtureRequest{
				id:     m["id"],
				method: method,
				params: params,
			}
			f.mu.Lock()
			f.requests = append(f.requests, request)
			f.mu.Unlock()
			result, drop := f.response(request)
			if f.handle != nil {
				result, drop = f.handle(request)
			}
			if drop {
				return
			}
			if f.beforeReply != nil {
				if f.beforeReply(request, server, reader) != nil {
					return
				}
			}
			id := request.id
			if f.badID == method {
				id = json.RawMessage("99999")
			}
			response, err := json.Marshal(map[string]any{
				"id":     id,
				"result": result,
			})
			if err != nil {
				return
			}
			if frame.Send(server, 1, response) != nil {
				return
			}
		}
	}()
	return p, nil
}
func (f *pipeFixture) response(r fixtureRequest) (any, bool) {
	s := f.selection
	b := s.Binding
	switch r.method {
	case "initialize":
		return map[string]any{
			"codexHome":      s.ExpectedCodexHome,
			"platformFamily": "unix",
			"platformOs":     "macos",
			"userAgent":      "source-only-fixture",
		}, false
	case "model/list":
		return map[string]any{
			"data": []any{map[string]any{
				"id":                        "catalogue-id",
				"model":                     b.Model,
				"displayName":               "Fixture Model",
				"hidden":                    false,
				"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": "high"}},
				"defaultReasoningEffort":    "high",
			}},
			"nextCursor": nil,
		}, false
	case "project/list":
		return map[string]any{
			"data": []any{map[string]any{
				"id":    b.ProjectID,
				"roots": []any{map[string]any{"path": b.Project.Path}},
			}},
			"nextCursor": nil,
		}, false
	case "thread/start", "thread/resume":
		kind := "readOnly"
		if s.Sandbox == "workspace-write" {
			kind = "workspaceWrite"
		}
		return map[string]any{
			"thread": map[string]any{
				"id":        "thread-exact",
				"projectId": b.ProjectID,
				"cwd":       b.Writer.Path,
			},
			"cwd":            b.Writer.Path,
			"model":          b.Model,
			"approvalPolicy": s.ApprovalPolicy,
			"sandbox":        map[string]any{"type": kind},
		}, false
	case "turn/start":
		return map[string]any{"turn": map[string]any{"id": "turn-exact"}}, false
	case "thread/read":
		return map[string]any{"thread": map[string]any{
			"id":        "thread-exact",
			"projectId": b.ProjectID,
			"cwd":       b.Writer.Path,
			"model":     b.Model,
		}}, false
	case "thread/turns/list":
		return map[string]any{
			"data": []any{map[string]any{
				"id":     "turn-exact",
				"status": "completed",
			}},
			"nextCursor": nil,
		}, false
	case "thread/items/list":
		return map[string]any{
			"data": []any{map[string]any{
				"turnId": "turn-exact",
				"item": map[string]any{
					"id":    "final-exact",
					"type":  "agentMessage",
					"phase": "final_answer",
					"text":  "source-only final",
				},
			}},
			"nextCursor": nil,
		}, false
	}
	return nil, true
}
func (f *pipeFixture) seen(method string) []fixtureRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []fixtureRequest
	for _, r := range f.requests {
		if r.method == method {
			out = append(out, r)
		}
	}
	return out
}
func testSelection() selectionclient.Selection {
	start := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	return selectionclient.Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:    task.Codex,
			ProfileID:   "fixture-profile",
			HostID:      "selected-host",
			ProjectID:   "saved-project",
			WorkspaceID: "writer",
			Project: task.Root{
				Path:               "/fixture/project",
				Device:             "1",
				Inode:              "10",
				GitCommonDirectory: "/fixture/project/.git",
			},
			Writer: task.Root{
				Path:               "/fixture/writer",
				Device:             "1",
				Inode:              "11",
				GitCommonDirectory: "/fixture/project/.git",
			},
			ModelAlias:   "selected",
			Model:        "fixture-model",
			Effort:       "high",
			ConfigDigest: strings.Repeat("a", 64),
		},
		ExecutablePath:    "/fixture/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/fixture/codex.sock",
		ExpectedCodexHome: "/fixture/provider-home",
		ScratchRoot:       "/fixture/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "never",
		GrantedAt:         start,
		ExpiresAt:         start.Add(time.Hour),
	}
}
func newFixture(t *testing.T) (*Client, *pipeFixture) {
	t.Helper()
	s := testSelection()
	f := &pipeFixture{selection: s}
	f.valid.Store(true)
	c, err := New(Options{
		Selection:       s,
		Boundary:        f,
		Now:             func() time.Time { return s.GrantedAt.Add(time.Minute) },
		Recheck:         func(context.Context, task.Binding) error { return nil },
		RecheckDispatch: fixtureDispatchCheck,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(ctx)
	})
	return c, f
}
func dispatch(s selectionclient.Selection, id string) clientport.Dispatch {
	return clientport.Dispatch{
		Intent: task.Intent{
			OperationID: id,
			TaskID:      "task-exact",
			Digest:      strings.Repeat("d", 64),
			Action:      task.Create,
			Binding:     s.Binding,
			Parent: task.Parent{
				ThreadID: "initiator",
				TurnID:   "initiator-turn",
			},
		},
		Message: "source-only bounded request",
	}
}
func completeRef() task.Reference {
	return task.Reference{
		ThreadID: "thread-exact",
		TurnID:   "turn-exact",
	}
}

// Explicit fake policy, not native Parent/Task authority qualification.
func fixtureDispatchCheck(context.Context, task.Intent) error { return nil }

type authorityVerifier func(context.Context, selectionclient.Selection) error

func (v authorityVerifier) Verify(ctx context.Context, s selectionclient.Selection) error {
	return v(ctx, s)
}

func authoritySnapshot() selectionclient.AuthoritySnapshot {
	start := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	// Exact taskPolicyIdentity bytes for an explicit, single-model TS policy.
	policy := `["farol-task-policy/1","codex",[["codex","selected",[["selected","fixture-model","high"]]]]]`
	hash := sha256.Sum256([]byte(policy))
	s := selectionclient.Selection{
		FullShell: true,
		Binding: task.Binding{
			Provider:     task.Codex,
			ProfileID:    "cpu-profile",
			HostID:       "cpu-host",
			ProjectID:    "saved-project",
			WorkspaceID:  "writer",
			ModelAlias:   "selected",
			Model:        "fixture-model",
			Effort:       "high",
			ConfigDigest: hex.EncodeToString(hash[:]),
			Project: task.Root{
				Path:               "/cpu/project",
				Device:             "1",
				Inode:              "10",
				GitCommonDirectory: "/cpu/project/.git",
			},
			Writer: task.Root{
				Path:               "/cpu/writer",
				Device:             "1",
				Inode:              "11",
				GitCommonDirectory: "/cpu/project/.git",
			},
		},
		ExecutablePath:    "/cpu/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/cpu/codex.sock",
		ExpectedCodexHome: "/cpu/provider-home",
		ScratchRoot:       "/cpu/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "on-request",
		GrantedAt:         start,
		ExpiresAt:         start.Add(time.Hour),
	}
	return selectionclient.AuthoritySnapshot{
		State:                      selectionclient.AuthorityReady,
		Selection:                  s,
		HostGeneration:             3,
		ComputerGeneration:         7,
		GrantHostGeneration:        3,
		GrantComputerGeneration:    7,
		Approved:                   true,
		Access:                     selectionclient.WorkspaceWrite,
		VerifiedWorkspaceID:        "writer",
		VerifiedComputerGeneration: 7,
		Handoff: selectionclient.HandoffQualification{
			ExecutablePath:           s.ExecutablePath,
			ExecutableSHA256:         s.ExecutableSHA256,
			Protocol:                 s.Protocol,
			SchemaSHA256:             s.SchemaSHA256,
			HostGeneration:           3,
			ProjectBoundCreateStatus: true,
		},
	}
}

func authorityFollowup(s selectionclient.Selection) selectionclient.FollowupQualification {
	return selectionclient.FollowupQualification{
		Selection: s,
		Witness: selectionclient.FollowupSchemaWitness{
			Kind:             selectionclient.FollowupSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("d", 64),
		},
	}
}

func authorityInterrupt(s selectionclient.Selection) selectionclient.InterruptQualification {
	return selectionclient.InterruptQualification{
		Selection: s,
		Witness: selectionclient.InterruptSchemaWitness{
			Kind:             selectionclient.InterruptSchemaKind,
			Protocol:         s.Protocol,
			BaseSchemaSHA256: s.SchemaSHA256,
			SchemaSHA256:     strings.Repeat("f", 64),
		},
	}
}

// Mutable fixture state is locked so actual concurrent readers can be race-tested.
type authorityCPU struct {
	mu        sync.Mutex
	snapshot  selectionclient.AuthoritySnapshot
	now       time.Time
	reads     int
	verifies  int
	onRead    func(int)
	onVerify  func(context.Context)
	readErr   error
	verifyErr error
}

func authorityFixture(t *testing.T, s selectionclient.AuthoritySnapshot) (*selectionclient.SelectionAuthority, *authorityCPU) {
	t.Helper()
	f := &authorityCPU{
		snapshot: s,
		now:      s.Selection.GrantedAt.Add(time.Minute),
	}
	a, err := selectionclient.NewSelectionAuthority(selectionclient.SelectionAuthorityOptions{
		Selected: s,
		ReadCurrent: func(ctx context.Context) (selectionclient.AuthoritySnapshot, error) {
			f.mu.Lock()
			f.reads++
			n, hook := f.reads, f.onRead
			f.mu.Unlock()
			if hook != nil {
				hook(n)
			}
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.snapshot, f.readErr
		},
		Verifier: authorityVerifier(func(ctx context.Context, actual selectionclient.Selection) error {
			if actual != s.Selection {
				return domain.ErrIdentity
			}
			f.mu.Lock()
			f.verifies++
			hook, err := f.onVerify, f.verifyErr
			f.mu.Unlock()
			if hook != nil {
				hook(ctx)
			}
			return err
		}),
		Now: func() time.Time {
			f.mu.Lock()
			defer f.mu.Unlock()
			return f.now
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return a, f
}

func (f *authorityCPU) change(fn func(*selectionclient.AuthoritySnapshot)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(&f.snapshot)
}
