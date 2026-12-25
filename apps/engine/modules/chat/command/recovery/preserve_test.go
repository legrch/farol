package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

const preserveRefused = "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"

// preserved is one preserved preparation over stdin with a service that
// publishes publication and, as the preservation service does, acknowledges
// only exactly what the host returned.
type preserved struct {
	code        int
	diagnostics string
	host        handoff.Publication
	hostErr     error
	input       store.PreservedRecoveryInput
	calls       int
}

func runPreserved(t *testing.T, publication handoff.Publication, stdin string, out *stream) preserved {
	t.Helper()
	return runPreservedTo(t, publication, stdin, out, out)
}

// runPreservedTo writes through w, whose deadlines are out's.
func runPreservedTo(t *testing.T, publication handoff.Publication, stdin string, out *stream, w io.Writer) preserved {
	t.Helper()
	var read, write time.Time
	in := &stream{Buffer: bytes.NewBufferString(stdin), read: &read, write: &write}
	out.read, out.write = &read, &write
	now := time.Now()
	var r preserved
	var diag bytes.Buffer
	d := Dependencies{BuildID: build, Now: func() time.Time { return now }, Preserve: func(ctx context.Context, cmd preservation.PreserveCommand) (*preservation.PreserveResult, error) {
		r.calls++
		r.input = cmd.Input
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(now.Add(Timeout)) || !read.Equal(deadline) || !write.Equal(deadline) {
			t.Fatalf("deadline %v, read %v, write %v", deadline, read, write)
		}
		r.host, r.hostErr = cmd.Host(publication)
		if r.hostErr != nil || r.host != publication {
			return nil, errors.Join(handoff.Unknown, r.hostErr)
		}
		return &preservation.PreserveResult{Acknowledgement: store.RecoveryAcknowledgement{HandoffID: "handoff", ReceiptDigest: "07", AckDigest: "09"}}, nil
	}}
	// The budget compares against the real clock after its start.
	started := false
	d.Now = func() time.Time {
		if !started {
			started = true
			return now
		}
		return time.Now()
	}
	r.code = RunPreserve(d, flags(devRoot), in, w, &diag)
	r.diagnostics = diag.String()
	return r
}

func TestPreservePublishesReadsTheExactAcknowledgementAndAcknowledges(t *testing.T) {
	out := &stream{Buffer: &bytes.Buffer{}}
	r := runPreserved(t, prepared, "{}\n"+ackLine(t, prepared), out)
	if r.code != 0 || r.diagnostics != "" || r.hostErr != nil || r.host != prepared || r.calls != 1 {
		t.Fatalf("Preserve = %+v", r)
	}
	if r.input.Profile != (recovery.RecoveryProfile{ProfileID: "p1", Root: devRoot, Device: 1, Inode: 2}) {
		t.Fatalf("profile = %+v", r.input.Profile)
	}
	publication, _ := json.Marshal(prepared)
	want := `{"schema":"farol-preserved-recovery-prepared/1","buildId":"build-1","publication":` + string(publication) + "}\n" +
		`{"schema":"farol-preserved-recovery-acknowledged/1","buildId":"build-1","acknowledgement":{"handoffId":"handoff","receiptDigest":"07","ackDigest":"09"}}` + "\n"
	if out.String() != want {
		t.Fatalf("output\n got %s\nwant %s", out.String(), want)
	}
}

func TestPreserveRefusesFlagsAndNamespaceBeforeIO(t *testing.T) {
	reads := 0
	d := Dependencies{BuildID: build, Now: func() time.Time { reads++; return time.Now() }, Preserve: func(context.Context, preservation.PreserveCommand) (*preservation.PreserveResult, error) {
		t.Fatal("refused input reached the service")
		return nil, nil
	}}
	for name, args := range map[string][]string{
		"invalid flags":     flags(devRoot)[:8],
		"installed root":    flags(installedRoot),
		"other namespace":   flags("/private/tmp/Farol/farol-state/go-core"),
		"other build":       append(flags(devRoot)[:9:9], "other"),
		"an extra argument": append(flags(devRoot), "--deadline", "5000"),
	} {
		reads = 0
		var diagnostics bytes.Buffer
		if code := RunPreserve(d, args, untouched{t}, untouched{t}, &diagnostics); code != 2 || reads != 1 || diagnostics.Len() != 0 {
			t.Fatalf("%s: exit %d after %d clock reads, %q", name, code, reads, diagnostics.String())
		}
	}
	// A spent budget at entry touches no stream.
	d.Now = func() time.Time { return time.Now().Add(-Timeout) }
	var diagnostics bytes.Buffer
	if code := RunPreserve(d, flags(devRoot), untouched{t}, untouched{t}, &diagnostics); code != 1 || diagnostics.String() != preserveRefused {
		t.Fatalf("spent budget = %d, %q", code, diagnostics.String())
	}
}

func TestPreserveRefusesAnInvalidSelectionSilently(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now, Preserve: func(context.Context, preservation.PreserveCommand) (*preservation.PreserveResult, error) {
		t.Fatal("refused selection reached the service")
		return nil, nil
	}}
	cases := map[string]string{
		"no newline":         `{}`,
		"empty":              "\n",
		"alias":              `{"ownerID":"x"}` + "\n",
		"unknown field":      `{"Other":1}` + "\n",
		"two values":         `{} {}` + "\n",
		"profile":            `{"Profile":{"Root":"/p"}}` + "\n",
		"oversize":           `{"OwnerID":"` + strings.Repeat("x", 65537) + `"}` + "\n",
		"129 mutations":      `{"Mutations":[` + strings.TrimSuffix(strings.Repeat(`{"Binding":{"Identity":{}}},`, 129), ",") + "]}\n",
		"an omitted binding": `{"Mutations":[{}]}` + "\n",
	}
	for name, raw := range malformedSelections([]string{`{"AccessDigest":%s}`, `{"Selection":{"HandoffDigest":%s}}`, `{"Selection":{"LifecycleDigest":%s}}`, `{"Selection":{"ResultsDigest":%s}}`}) {
		cases[name] = raw + "\n"
	}
	for name, stdin := range cases {
		var read, write time.Time
		out := &stream{Buffer: &bytes.Buffer{}, read: &read, write: &write}
		var diagnostics bytes.Buffer
		if code := RunPreserve(d, flags(devRoot), &stream{Buffer: bytes.NewBufferString(stdin), read: &read, write: &write}, out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.Len() != 0 {
			t.Errorf("%s: exit %d, %q, %q", name, code, out.String(), diagnostics.String())
		}
	}
}

func TestPreserveDeliveryFailures(t *testing.T) {
	// A failed publication write is the host's error; the ACK is never read.
	out := &stream{Buffer: &bytes.Buffer{}, fail: 1}
	r := runPreserved(t, prepared, "{}\n"+ackLine(t, prepared), out)
	if r.code != 1 || r.diagnostics != preserveRefused || r.hostErr != handoff.Unknown || out.Len() != 0 {
		t.Fatalf("publication write = %+v", r)
	}
	// A short publication write is never a publication.
	short := &shortStream{stream: stream{Buffer: &bytes.Buffer{}}, n: 3}
	r = runPreservedTo(t, prepared, "{}\n"+ackLine(t, prepared), &short.stream, short)
	if r.code != 1 || r.diagnostics != preserveRefused || r.hostErr != handoff.Unknown {
		t.Fatalf("short publication = %+v", r)
	}
	// A failed final line exits 1 with the diagnostic, though the ACK is
	// durable.
	out = &stream{Buffer: &bytes.Buffer{}, fail: 2}
	if r := runPreserved(t, prepared, "{}\n"+ackLine(t, prepared), out); r.code != 1 || r.diagnostics != preserveRefused || r.hostErr != nil || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("final line = %+v", r)
	}
	// A refused preparation prints nothing.
	var read, write time.Time
	in := &stream{Buffer: bytes.NewBufferString("{}\n"), read: &read, write: &write}
	out = &stream{Buffer: &bytes.Buffer{}, read: &read, write: &write}
	var diag bytes.Buffer
	d := Dependencies{BuildID: build, Now: time.Now, Preserve: func(context.Context, preservation.PreserveCommand) (*preservation.PreserveResult, error) {
		return nil, handoff.Refused
	}}
	if code := RunPreserve(d, flags(devRoot), in, out, &diag); code != 1 || diag.String() != preserveRefused || out.Len() != 0 {
		t.Fatalf("refused = %d, %q, %q", code, diag.String(), out.String())
	}
}

func TestPreserveRefusesAPreservedACKMissingAFieldOrWithAShortDigest(t *testing.T) {
	line := ackLine(t, prepared)
	exact := `"ReceiptDigest":` + digest(prepared.ReceiptDigest)
	cases := map[string]string{
		"short digest": strings.Replace(line, exact, `"ReceiptDigest":`+malformedDigests(prepared.ReceiptDigest)["truncated"], 1),
	}
	for _, field := range []string{"Binding", "HandoffID", "ReceiptDigest"} {
		var value map[string]map[string]json.RawMessage
		if err := json.Unmarshal([]byte(line), &value); err != nil || value["Publication"][field] == nil {
			t.Fatal("publication encoding changed", field, err)
		}
		delete(value["Publication"], field)
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		cases["missing "+field] = string(raw) + "\n"
	}
	for name, ack := range cases {
		out := &stream{Buffer: &bytes.Buffer{}}
		r := runPreserved(t, prepared, "{}\n"+ack, out)
		if r.code != 1 || r.diagnostics != preserveRefused || r.host != (handoff.Publication{}) || r.hostErr != handoff.Unknown || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("%s: %+v, output %q", name, r, out.String())
		}
	}
}

func TestPreserveCommandIsNamed(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now}
	if NewPreserve(d).Name != "prepare-preserved-recovery" {
		t.Fatal("name changed")
	}
	if NewPreserve(d).Run(flags(installedRoot), nil, nil, io.Discard) != 2 {
		t.Fatal("the installed namespace was accepted")
	}
}

// shortStream writes at most n bytes of each write and reports success.
type shortStream struct {
	stream
	n int
}

func (s *shortStream) Write(p []byte) (int, error) {
	n, _ := s.stream.Write(p[:min(s.n, len(p))])
	return n, nil
}

func TestEmitWritesOneLineInsideTheBudget(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Hour)
	defer cancel()
	var out bytes.Buffer
	if err := emit(ctx, &out, map[string]int{"a": 1}); err != nil || out.String() != "{\"a\":1}\n" {
		t.Fatalf("emit = %q, %v", out.String(), err)
	}
	if err := emit(ctx, shortWriter{3}, map[string]int{"a": 1}); err != handoff.Unknown {
		t.Fatal(err)
	}
	if err := emit(ctx, failingWriter{}, map[string]int{"a": 1}); err != handoff.Unknown {
		t.Fatal(err)
	}
	if err := emit(ctx, &out, func() {}); err == nil || err == handoff.Unknown {
		t.Fatal("an unencodable value is its own error", err)
	}
	cancel()
	out.Reset()
	if err := emit(ctx, &out, map[string]int{"a": 1}); err != handoff.Unknown || out.Len() != 0 {
		t.Fatal("a spent budget wrote", err)
	}
}
