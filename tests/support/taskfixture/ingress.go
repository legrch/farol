package taskfixture

// Source-only aggregate: shipping Owner and concrete Codex Client; existing
// atomic memory backing port and a strict net.Pipe RPC script.
// No native socket/process, filesystem qualification, account or inference.

import (
	"bufio"
	"context"
	"crypto/sha1"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	admissioncap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/admission"
	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	boundaryclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/boundary"
	codexclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
	taskrepo "github.com/legrch/farol/apps/engine/modules/task/infra/repos/task"
)

type TaskIngressTestRPC struct {
	ID     json.RawMessage            `json:"id"`
	Method string                     `json:"method"`
	Params map[string]json.RawMessage `json:"params"`
}

type TaskIngressTestTurn struct {
	ID     string
	Status string
}

type TaskIngressTestPipe struct {
	Selection           selectionclient.Selection
	Mu                  sync.Mutex
	Requests            []TaskIngressTestRPC
	ReplyError          string
	Turns               []TaskIngressTestTurn
	Launches            atomic.Int32
	ReadReplyBytes      atomic.Int64
	DropTurn            bool
	DropSteer           bool
	BareRead            bool
	threadReads         int
	LateMembershipField string
	Notifications       func(TaskIngressTestRPC) [][]byte
}

type taskIngressTestProcess struct {
	net.Conn
	done <-chan struct{}
}

func (p *taskIngressTestProcess) Wait(ctx context.Context) error {
	select {
	case <-p.done:
		return nil
	case <-ctx.Done():
		return domain.ErrUnknown
	}
}

func (f *TaskIngressTestPipe) Verify(ctx context.Context, s selectionclient.Selection) error {
	if ctx.Err() != nil || s != f.Selection {
		return domain.ErrIdentity
	}
	return nil // A matching scripted value is not a native qualification.
}

func (f *TaskIngressTestPipe) Launch(ctx context.Context, s selectionclient.Selection) (boundaryclient.Process, error) {
	if err := f.Verify(ctx, s); err != nil {
		return nil, err
	}
	f.Launches.Add(1)
	client, server := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		reader := bufio.NewReader(server)
		line, err := reader.ReadString('\n')
		if err != nil || line != "GET /rpc HTTP/1.1\r\n" {
			return
		}
		key := ""
		for {
			line, err = reader.ReadString('\n')
			if err != nil {
				return
			}
			if line == "\r\n" {
				break
			}
			if strings.HasPrefix(line, "Sec-WebSocket-Key: ") {
				key = strings.TrimSpace(strings.TrimPrefix(line, "Sec-WebSocket-Key: "))
			}
		}
		if key == "" {
			return
		}
		digest := sha1.Sum([]byte(key + "258EAFA5-E914-47DA-95CA-C5AB0DC85B11"))
		if taskIngressTestWrite(server, []byte("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: "+base64.StdEncoding.EncodeToString(digest[:])+"\r\n\r\n")) != nil {
			return
		}
		for {
			raw, err := taskIngressTestFrame(reader)
			if err != nil {
				f.Mu.Lock()
				f.ReplyError = "frame: " + err.Error()
				f.Mu.Unlock()
				return
			}
			var req TaskIngressTestRPC
			if json.Unmarshal(raw, &req) != nil {
				return
			}
			if req.Method == "initialized" && len(req.ID) == 0 {
				continue
			}
			if len(req.ID) == 0 || req.Params == nil {
				return
			}
			f.Mu.Lock()
			f.Requests = append(f.Requests, req)
			out, err := f.reply(req)
			if err != nil {
				f.ReplyError = req.Method + ": " + err.Error()
			}
			drop := (req.Method == "turn/start" && f.DropTurn) || (req.Method == "turn/steer" && f.DropSteer)
			notifications := f.Notifications
			f.Mu.Unlock()
			if err != nil || drop {
				return
			}
			if notifications != nil {
				for _, notification := range notifications(req) {
					if taskIngressTestSend(server, notification) != nil {
						return
					}
				}
			}
			response, err := json.Marshal(map[string]any{
				"id":     req.ID,
				"result": out,
			})
			if req.Method == "thread/read" {
				f.ReadReplyBytes.Store(int64(len(response)))
			}
			f.Mu.Lock()
			f.Mu.Unlock()
			if err != nil {
				return
			}
			if taskIngressTestSend(server, response) != nil {
				return
			}
		}
	}()
	return &taskIngressTestProcess{
		Conn: client,
		done: done,
	}, nil
}

func taskIngressTestSend(w io.Writer, data []byte) error {
	header := []byte{0x81, 0}
	switch {
	case len(data) < 126:
		header[1] = byte(len(data))
	case len(data) <= 65535:
		header[1] = 126
		header = binary.BigEndian.AppendUint16(header, uint16(len(data)))
	default:
		header[1] = 127
		header = binary.BigEndian.AppendUint64(header, uint64(len(data)))
	}
	return taskIngressTestWrite(w, append(header, data...))
}

func taskIngressTestWrite(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrNoProgress
		}
		b = b[n:]
	}
	return nil
}

func taskIngressTestFrame(r io.Reader) ([]byte, error) {
	var h [2]byte
	if _, err := io.ReadFull(r, h[:]); err != nil {
		return nil, err
	}
	if h[0] != 0x81 || h[1]&0x80 == 0 {
		return nil, errors.New("non-text or unmasked script request")
	}
	size := uint64(h[1] & 127)
	if size == 126 {
		var b [2]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		size = uint64(binary.BigEndian.Uint16(b[:]))
	} else if size == 127 {
		var b [8]byte
		if _, err := io.ReadFull(r, b[:]); err != nil {
			return nil, err
		}
		size = binary.BigEndian.Uint64(b[:])
	}
	if size > 65536 {
		return nil, errors.New("oversized script request")
	}
	var mask [4]byte
	if _, err := io.ReadFull(r, mask[:]); err != nil {
		return nil, err
	}
	b := make([]byte, int(size))
	if _, err := io.ReadFull(r, b); err != nil {
		return nil, err
	}
	for n := range b {
		b[n] ^= mask[n%4]
	}
	return b, nil
}

func taskIngressTestString(m map[string]json.RawMessage, key string) string {
	var s string
	_ = json.Unmarshal(m[key], &s)
	return s
}

func (f *TaskIngressTestPipe) reply(q TaskIngressTestRPC) (any, error) {
	b := f.Selection.Binding
	switch q.Method {
	case "initialize":
		return map[string]any{
			"codexHome":      f.Selection.ExpectedCodexHome,
			"platformFamily": "unix",
			"platformOs":     "macos",
			"userAgent":      "CPU source script",
		}, nil
	case "model/list":
		return map[string]any{
			"data": []any{map[string]any{
				"id":                        "model-row",
				"model":                     b.Model,
				"displayName":               "CPU Fixture",
				"hidden":                    false,
				"supportedReasoningEfforts": []any{map[string]any{"reasoningEffort": b.Effort}},
				"defaultReasoningEffort":    b.Effort,
			}},
			"nextCursor": nil,
		}, nil
	case "project/list":
		return map[string]any{
			"data": []any{map[string]any{
				"id":    b.ProjectID,
				"roots": []any{map[string]any{"path": b.Project.Path}},
			}},
			"nextCursor": nil,
		}, nil
	case "thread/start":
		if taskIngressTestString(q.Params, "projectId") != b.ProjectID || taskIngressTestString(q.Params, "cwd") != b.Writer.Path || taskIngressTestString(q.Params, "model") != b.Model || taskIngressTestString(q.Params, "approvalPolicy") != f.Selection.ApprovalPolicy {
			return nil, errors.New("thread selection changed")
		}
		return f.loaded(), nil
	case "thread/resume":
		if taskIngressTestString(q.Params, "threadId") != "thread-exact" || string(q.Params["excludeTurns"]) != "true" || taskIngressTestString(q.Params, "cwd") != b.Writer.Path || taskIngressTestString(q.Params, "model") != b.Model || taskIngressTestString(q.Params, "sandbox") != f.Selection.Sandbox || taskIngressTestString(q.Params, "approvalPolicy") != f.Selection.ApprovalPolicy {
			return nil, errors.New("resume selection changed")
		}
		return f.loaded(), nil
	case "turn/start":
		if taskIngressTestString(q.Params, "threadId") != "thread-exact" || taskIngressTestString(q.Params, "cwd") != b.Writer.Path || taskIngressTestString(q.Params, "model") != b.Model || taskIngressTestString(q.Params, "effort") != b.Effort {
			return nil, errors.New("turn selection changed")
		}
		var policy struct {
			Type    string   `json:"type"`
			Network bool     `json:"networkAccess"`
			Roots   []string `json:"writableRoots"`
		}
		if json.Unmarshal(q.Params["sandboxPolicy"], &policy) != nil || policy.Type != "workspaceWrite" || policy.Network || !reflect.DeepEqual(policy.Roots, []string{b.Writer.Path}) {
			return nil, errors.New("policy changed")
		}
		id := fmt.Sprintf("turn-%d", len(f.Turns)+1)
		f.Turns = append(f.Turns, TaskIngressTestTurn{id, "inProgress"})
		return map[string]any{"turn": map[string]any{"id": id}}, nil
	case "thread/read":
		if taskIngressTestString(q.Params, "threadId") != "thread-exact" {
			return nil, errors.New("foreign thread")
		}
		f.threadReads++
		thread := map[string]any{
			"id":        "thread-exact",
			"projectId": b.ProjectID,
			"cwd":       b.Writer.Path,
			"model":     b.Model,
		}
		if f.threadReads == 2 && f.LateMembershipField != "" {
			thread[f.LateMembershipField] = "foreign"
		}
		if !f.BareRead {
			state := "idle"
			if len(f.Turns) > 0 && f.Turns[len(f.Turns)-1].Status == "inProgress" {
				state = "active"
			}
			thread["status"] = map[string]any{
				"type":        state,
				"activeFlags": []string{},
			}
		}
		return map[string]any{"thread": thread}, nil
	case "turn/steer":
		if len(q.Params) != 3 || taskIngressTestString(q.Params, "threadId") != "thread-exact" {
			return nil, errors.New("steer selected another thread or policy")
		}
		id := taskIngressTestString(q.Params, "expectedTurnId")
		if len(f.Turns) == 0 || f.Turns[len(f.Turns)-1] != (TaskIngressTestTurn{id, "inProgress"}) {
			return nil, errors.New("steer selected another active turn")
		}
		var input []map[string]json.RawMessage
		if json.Unmarshal(q.Params["input"], &input) != nil || len(input) != 1 || taskIngressTestString(input[0], "type") != "text" || taskIngressTestString(input[0], "text") == "" {
			return nil, errors.New("steer input changed")
		}
		return map[string]any{"turnId": id}, nil
	case "thread/turns/list":
		if taskIngressTestString(q.Params, "threadId") != "thread-exact" {
			return nil, errors.New("foreign turns")
		}
		limit := 100
		_ = json.Unmarshal(q.Params["limit"], &limit)
		rows := []any{}
		for n := len(f.Turns) - 1; n >= 0 && len(rows) < limit; n-- {
			turn := f.Turns[n]
			rows = append(rows, map[string]any{
				"id":     turn.ID,
				"status": turn.Status,
			})
		}
		return map[string]any{
			"data":       rows,
			"nextCursor": nil,
		}, nil
	case "thread/items/list":
		id := taskIngressTestString(q.Params, "turnId")
		if taskIngressTestString(q.Params, "threadId") != "thread-exact" {
			return nil, errors.New("foreign items")
		}
		found := false
		for _, turn := range f.Turns {
			if turn.ID == id && turn.Status == "completed" {
				found = true
			}
		}
		if !found {
			return nil, errors.New("terminal item requested before completion")
		}
		return map[string]any{
			"data": []any{map[string]any{
				"turnId": id,
				"item": map[string]any{
					"id":    "final-" + id,
					"type":  "agentMessage",
					"phase": "final_answer",
					"text":  "retained " + id,
				},
			}},
			"nextCursor": nil,
		}, nil
	}
	return nil, errors.New("unexpected script RPC")
}

// loaded is the answer to thread/start and thread/resume: neither starts a turn.
func (f *TaskIngressTestPipe) loaded() map[string]any {
	b := f.Selection.Binding
	return map[string]any{
		"thread": map[string]any{
			"id":        "thread-exact",
			"projectId": b.ProjectID,
			"cwd":       b.Writer.Path,
			"model":     b.Model,
		},
		"cwd":            b.Writer.Path,
		"model":          b.Model,
		"approvalPolicy": f.Selection.ApprovalPolicy,
		"sandbox":        map[string]any{"type": "workspaceWrite"},
	}
}

func (f *TaskIngressTestPipe) Count(method string) int {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	n := 0
	for _, r := range f.Requests {
		if r.Method == method {
			n++
		}
	}
	return n
}

func (f *TaskIngressTestPipe) Methods() []string {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	methods := make([]string, len(f.Requests))
	for n, request := range f.Requests {
		methods[n] = request.Method
	}
	return methods
}

func (f *TaskIngressTestPipe) Complete(id string) {
	f.Mu.Lock()
	defer f.Mu.Unlock()
	for n := range f.Turns {
		if f.Turns[n].ID == id {
			f.Turns[n].Status = "completed"
		}
	}
}

type TaskIngressTestFixture struct {
	Store     *TaskRuntimeTestMemory
	owner     *admissioncap.Capability
	Route     *admissioncap.Route
	Authority *TaskRuntimeTestAuthority
	Client    *codexclient.Client
	Pipe      *TaskIngressTestPipe
}

func TaskIngressTestSetupProfile(t *testing.T, drop bool, profile string, options ...func(*selectionclient.Selection)) *TaskIngressTestFixture {
	t.Helper()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	b := task.Binding{
		Provider:    task.Codex,
		ProfileID:   profile,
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
	}
	selected := selectionclient.Selection{
		Binding:           b,
		ExecutablePath:    "/fixture/bin/codex",
		ExecutableSHA256:  strings.Repeat("b", 64),
		SocketPath:        "/fixture/codex.sock",
		ExpectedCodexHome: "/fixture/provider-home",
		ScratchRoot:       "/fixture/scratch",
		Protocol:          "codex-app-server/v2",
		SchemaSHA256:      strings.Repeat("c", 64),
		Sandbox:           "workspace-write",
		ApprovalPolicy:    "never",
		GrantedAt:         now,
		ExpiresAt:         now.Add(time.Hour),
	}
	for _, option := range options {
		option(&selected)
	}
	pipe := &TaskIngressTestPipe{
		Selection: selected,
		DropTurn:  drop,
	}
	a := &TaskRuntimeTestAuthority{Binding: b}
	client, err := codexclient.New(codexclient.Options{
		Selection: selected,
		Boundary:  pipe,
		Now:       func() time.Time { return now.Add(time.Minute) },
		Recheck:   a.Recheck,
		RecheckDispatch: func(ctx context.Context, intent task.Intent) error {
			return a.Recheck(ctx, intent.Binding)
		},
		Followup: selectionclient.FollowupQualification{
			Selection: selected,
			Witness: selectionclient.FollowupSchemaWitness{
				Kind:             selectionclient.FollowupSchemaKind,
				Protocol:         selected.Protocol,
				BaseSchemaSHA256: selected.SchemaSHA256,
				SchemaSHA256:     strings.Repeat("d", 64),
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		if err := client.Close(ctx); err != nil {
			t.Errorf("script client cleanup: %v", err)
		}
	})
	store := &TaskRuntimeTestMemory{Ops: map[string]repoport.OperationRecord{}}
	owner, err := admissioncap.New(store, "task", &taskrepo.Standing{})
	if err != nil {
		t.Fatal(err)
	}
	f := &TaskIngressTestFixture{
		Store:     store,
		owner:     owner,
		Authority: a,
		Client:    client,
		Pipe:      pipe,
	}
	f.SelectTurn(t, 1)
	return f
}

func (f *TaskIngressTestFixture) SelectTurn(t *testing.T, epoch uint64) {
	t.Helper()
	route, err := f.owner.Select(task.CurrentBinding{
		OwnerID:       "owner",
		SessionID:     "authority-session",
		TaskID:        "task",
		TaskEpoch:     epoch,
		ParticipantID: "participant",
		TurnID:        fmt.Sprintf("farol-turn-%d", epoch),
	})
	if err != nil {
		t.Fatal(err)
	}
	f.Route = route
}
