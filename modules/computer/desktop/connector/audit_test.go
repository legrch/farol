package connector

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/modules/computer/app/ports/client"
	processsvc "github.com/legrch/farol/modules/computer/app/services/process"
	"github.com/legrch/farol/transport/desktop"
)

// Each refusal reuses the valid body and connector that the live audit
// accepts, and changes only the effect ID or the backend lifetime.
func TestAuditMethodReportsOnlyObservedPublications(t *testing.T) {
	connector := func() *processsvc.Connector {
		return processsvc.NewConnector(processsvc.ConnectorDependencies{Valid: desktop.ValidID})
	}
	method := AuditMethod(context.Background(), connector)
	invalid, _ := desktop.InvalidRequest()
	body, _ := json.Marshal(wire.ComputerProcessAuditRequest{OperationId: "operation", BuildId: "build", RuntimeId: "runtime"})
	out, err := method.Handle(context.Background(), desktop.Request{Body: body})
	if err != nil || out.Status != "ok" {
		t.Fatal("audit", out, err)
	}
	var result wire.ComputerProcessAuditResult
	if json.Unmarshal(out.Data, &result) != nil || result.State != "not_observed" || result.Fact != nil {
		t.Fatal("an unobserved operation disclosed a fact", string(out.Data))
	}
	if out, err := method.Handle(context.Background(), desktop.Request{OperationID: "effect", Body: body}); err != nil || out.Code != invalid.Code {
		t.Fatal("an effect ID reached the read-only audit", out, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if out, err := AuditMethod(ended, connector).Handle(context.Background(), desktop.Request{Body: body}); err != nil || out.Code != invalid.Code {
		t.Fatal("audit after the backend lifetime", out, err)
	}
}

func TestAuditExcerptOmitsEmptyFields(t *testing.T) {
	got := auditExcerptWire(processsvc.AuditExcerpt{State: "available", Text: "x"})
	if got.State != "available" || got.Reason != nil || got.Text == nil || *got.Text != "x" {
		t.Fatal("excerpt", got)
	}
}

// The audit detail as sent and as measured against the entry limit.
func TestAuditDetailsGoldenBytes(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value processsvc.AuditDetails
		want  string
	}{
		{"AuditFull", processsvc.AuditDetails{Command: processsvc.AuditExcerpt{State: "filtered", Text: "a<b>&c\u2028ж"}, Stdout: processsvc.AuditExcerpt{State: "withheld", Reason: "entry_limit"}, Stderr: processsvc.AuditExcerpt{State: "filtered-truncated", Reason: "reason", Text: "text"}}, `{"command":{"state":"filtered","text":"a\u003cb\u003e\u0026c\u2028ж"},"stdout":{"state":"withheld","reason":"entry_limit"},"stderr":{"state":"filtered-truncated","reason":"reason","text":"text"}}`},
		{"AuditZero", processsvc.AuditDetails{}, `{"command":{"state":""},"stdout":{"state":""},"stderr":{"state":""}}`},
	} {
		got, err := json.Marshal(auditRecord(tc.value))
		if err != nil || string(got) != tc.want {
			t.Errorf("changed bytes: %s %s %v", tc.name, got, err)
		}
		if size, err := (AuditCodec{}).Size(tc.value); err != nil || size != len(tc.want) {
			t.Error(tc.name, "measured another form", size, err)
		}
		var read auditDetails
		if err := json.Unmarshal([]byte(tc.want), &read); err != nil || !reflect.DeepEqual(read, auditRecord(tc.value)) {
			t.Error(tc.name, "no longer reads", err)
		}
	}
}

func keepAudit(value string) (string, error) { return value, nil }

func completeAudit(command, stdout, stderr string) processsvc.AuditInput {
	return processsvc.AuditInput{Command: command, Stdout: []byte(stdout), Stderr: []byte(stderr), OutputDrained: true, StdoutNext: uint64(len(stdout)), StdoutBytes: uint64(len(stdout)), StderrNext: uint64(len(stderr)), StderrBytes: uint64(len(stderr))}
}

// The application's excerpt and entry limits.
const auditExcerptLimit, auditEntryLimit = 2 * 1024, 12 * 1024

func TestProjectionBoundsEncodedEntry(t *testing.T) {
	quotes := strings.Repeat("\"", auditExcerptLimit)
	got := processsvc.ProjectAudit(completeAudit(quotes, quotes, quotes), keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit {
		t.Fatal("encoded entry exceeded limit")
	}
}

func TestProjectionBoundsEncodedEntryWhenOutputIsIncomplete(t *testing.T) {
	in := completeAudit(strings.Repeat("&", auditExcerptLimit), "partial", "")
	in.OutputLimited = true
	got := processsvc.ProjectAudit(in, keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) > auditEntryLimit || got.Command.State != "withheld" || got.Command.Reason != "entry_limit" || got.Stdout.Reason != "source_incomplete" || got.Stderr.Reason != "source_incomplete" {
		t.Fatal("incomplete capture exceeded encoded entry limit")
	}
}

// The entry bound is inclusive: exactly the limit in encoded bytes is kept and
// one more withholds the output streams.
func TestProjectionEntryBoundIsExact(t *testing.T) {
	command, stdout, stderr := strings.Repeat(">", 900), strings.Repeat("<", 900), strings.Repeat("&", 227)+"aaaa"
	got := processsvc.ProjectAudit(completeAudit(command, stdout, stderr), keepAudit, AuditCodec{})
	encoded, err := json.Marshal(auditRecord(got))
	if err != nil || len(encoded) != auditEntryLimit || got.Command.Text != command || got.Stdout.Text != stdout || got.Stderr.Text != stderr {
		t.Fatal("an entry of exactly the limit was not kept", len(encoded), err)
	}
	got = processsvc.ProjectAudit(completeAudit(command, stdout, stderr+"a"), keepAudit, AuditCodec{})
	withheld := client.AuditExcerpt{State: "withheld", Reason: "entry_limit"}
	if got.Command.Text != command || got.Stdout != withheld || got.Stderr != withheld {
		t.Fatalf("one byte over the limit: %+v", got)
	}
}

type carriedLog struct {
	closed  int
	stopped []bool
}

func (*carriedLog) Host() map[string]desktop.Method {
	return map[string]desktop.Method{"operation.log.flush": {}}
}
func (*carriedLog) Socket(desktop.Method) map[string]desktop.Method { return nil }
func (l *carriedLog) Close()                                        { l.closed++ }
func (l *carriedLog) Stopped(confirmed bool)                        { l.stopped = append(l.stopped, confirmed) }

func TestTheConnectorCarriesTheOperationsLog(t *testing.T) {
	d := connectorDependencies(t)
	d.Admission = &connectorOpenAdmission{}
	c, err := New(context.Background(), d)
	if err != nil {
		t.Fatal(err)
	}
	log := &carriedLog{}
	c.Log = log
	if _, offered := c.Methods()["operation.log.flush"]; !offered {
		t.Fatal("not on the host pipe")
	}
	if c.ProcessEnd(context.Background(), "operation", "build", "runtime") != nil {
		t.Fatal("an end nobody observed")
	}
	if err := c.Shutdown(); err != nil || log.closed != 1 {
		t.Fatal("not closed with the connector", err, log.closed)
	}
	if c.ProcessEnd(context.Background(), "operation", "build", "runtime") != nil {
		t.Fatal("read after the lifetime")
	}
}

func TestTheConnectorTellsTheLogHowTheStopEnded(t *testing.T) {
	log := &carriedLog{}
	(&Connector{}).Stopped(nil)
	var none *Connector
	none.Stopped(nil)
	c := &Connector{}
	c.Log = log
	c.Stopped(nil)
	c.Stopped(errors.New("one owner did not confirm"))
	if !slices.Equal(log.stopped, []bool{true, false}) {
		t.Fatal(log.stopped)
	}
}
