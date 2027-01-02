package evidence

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect/v2"
	"github.com/legrch/netgex/rpc"

	"github.com/legrch/farol/apps/engine/kernel/domain/fence"
	evidencesvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/evidence"
	evidencerepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/evidence"
	"github.com/legrch/farol/gen/computer/v1/computerv1connect"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/invocation"
)

type publisher struct {
	err  error
	seen []evidencesvc.PublishReportCommand
}

func (p *publisher) PublishReport(_ context.Context, cmd evidencesvc.PublishReportCommand) (*evidencesvc.PublishReportResult, error) {
	p.seen = append(p.seen, cmd)
	if p.err != nil {
		return nil, p.err
	}
	return &evidencesvc.PublishReportResult{
		FileName: "support.json",
		Bytes:    7,
		SHA256:   strings.Repeat("c", 64),
	}, nil
}

// served are the methods over p, opened as boot does.
func served(t *testing.T, p Publisher, claim func(string) error) map[string]envelope.Method {
	t.Helper()
	server := connect.NewServer()
	New(p).Register(server)
	opened, err := rpc.Bind(server, invocation.Name, computerv1connect.EvidenceServiceExportProcedure)
	if err != nil {
		t.Fatal(err)
	}
	return Methods(opened, claim)
}

func call(t *testing.T, methods map[string]envelope.Method, operation string, raw []byte) (string, string, string) {
	t.Helper()
	method := methods["computer.support.export"]
	if len(methods) != 1 || !method.Concurrent || !wire.RequiresOperationID("computer.support.export") {
		t.Fatal(methods)
	}
	out, err := method.Handle(t.Context(), envelope.Request{
		RequestID:   "r",
		OperationID: operation,
		Body:        raw,
	})
	if err != nil {
		t.Fatal(err)
	}
	return out.Status, out.Code, string(out.Data)
}

func once() func(string) error {
	claimed := fence.New()
	return claimed.Claim
}

// unwritten is the real publication over a file that must stay absent, and a
// request that names it.
func unwritten(t *testing.T) (Publisher, []byte, func()) {
	t.Helper()
	target := filepath.Join(t.TempDir(), "support.json")
	real := evidencesvc.New(evidencesvc.Deps{
		Log:      evidencesvc.Unread{},
		Settings: evidencesvc.Unread{},
		Files:    evidencerepo.Repo{},
		Timers:   clock.System{},
	})
	raw := body(func(in map[string]any) { in["target"] = target })
	return real, raw, func() {
		t.Helper()
		if _, err := os.Lstat(target); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("a file was written", err)
		}
	}
}

// spent proves that raw, a whole request, is not published under operation.
func spent(t *testing.T, methods map[string]envelope.Method, operation string, raw []byte) {
	t.Helper()
	if status, code, data := call(t, methods, operation, raw); status != "unknown" || code != codeUnknown || data != "" {
		t.Fatal(status, code, data)
	}
}

func TestOnlyAComposedLaunchHasAServer(t *testing.T) {
	composed, absent := new(struct{}), (*struct{})(nil)
	for name, got := range map[string]*Server{
		"no settings": Where(absent, func() *Server { return New(&publisher{}) }),
		"no report":   Where(composed, nil),
		"no server":   Where(composed, func() *Server { return nil }),
	} {
		if got != nil {
			t.Fatal(name, got)
		}
		// Its procedure is bound all the same.
		server := connect.NewServer()
		got.Register(server)
		if _, err := rpc.Bind(server, invocation.Name, computerv1connect.EvidenceServiceExportProcedure); err != nil {
			t.Fatal(name, err)
		}
	}
	held := New(&publisher{})
	if got := Where(composed, func() *Server { return held }); got != held {
		t.Fatal(got)
	}
}

func TestARepeatedOperationWritesNothing(t *testing.T) {
	p := &publisher{}
	methods := served(t, p, once())
	call(t, methods, "operation-1", body(nil))
	if status, code, _ := call(t, methods, "operation-1", body(nil)); status != "unknown" || code != codeUnknown || len(p.seen) != 1 {
		t.Fatal(status, code, len(p.seen))
	}
	real, raw, absent := unwritten(t)
	claim := once()
	if err := claim("operation-1"); err != nil {
		t.Fatal(err)
	}
	if status, code, _ := call(t, served(t, real, claim), "operation-1", raw); status != "unknown" || code != codeUnknown {
		t.Fatal(status, code)
	}
	absent()
}

// Its operation ID is spent by then, so the answer is that nothing is known.
func TestACallerThatLeftWritesNothing(t *testing.T) {
	real, raw, absent := unwritten(t)
	p := &publisher{}
	gone, leave := context.WithCancel(t.Context())
	leave()
	for _, each := range []Publisher{p, real} {
		methods := served(t, each, once())
		out, err := methods["computer.support.export"].Handle(gone, envelope.Request{
			OperationID: "operation",
			Body:        raw,
		})
		if err != nil || out.Status != "unknown" || out.Code != codeUnknown || out.Data != nil {
			t.Fatal(out, err)
		}
		spent(t, methods, "operation", raw)
	}
	if len(p.seen) != 0 {
		t.Fatal("a caller that left reached the publisher")
	}
	absent()
}

func TestARefusedWriterWritesNothing(t *testing.T) {
	real, raw, absent := unwritten(t)
	methods := served(t, real, once())
	refused := bytes.Replace(raw, []byte(writer), []byte("another"), 1)
	if status, code, data := call(t, methods, "operation-1", refused); status != "refused" || code != "invalid_ingress_request" || data != "" {
		t.Fatal(status, code, data)
	}
	spent(t, methods, "operation-1", raw)
	absent()
}
