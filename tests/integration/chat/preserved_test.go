package chat_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	recoverycommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/recovery"
)

type preservedProfileInspectionInput = store.PreservedRecoveryInput

// The family's entry points now live in the Chat recovery adapter and the
// preservation service, composed exactly as boot registers them. These
// test-only shims keep the existing tests' calls; each adds nothing but the
// composition.
func runPreservedProfilePreparation(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunPreserve(preservedRecovery(), args, in, out, diagnostics)
}

// preservedRecovery is the preservation role as boot registers it.
func preservedRecovery() recoverycommand.Dependencies {
	return container.ChatPreservation(boot.BuildID)
}

// preservedDeadlineRecovery is the composition whose deadline starts at entry,
// Timeout before deadline. The removed private deadline seam compared its
// budget against the real clock, so every later read is the real clock.
func preservedDeadlineRecovery(deadline time.Time) recoverycommand.Dependencies {
	d := preservedRecovery()
	started := false
	d.Now = func() time.Time {
		if !started {
			started = true
			return deadline.Add(-recoverycommand.Timeout)
		}
		return time.Now()
	}
	return d
}

func runPreservedProfilePreparationDeadline(args []string, in io.Reader, out, diagnostics io.Writer, deadline time.Time) int {
	return recoverycommand.RunPreserve(preservedDeadlineRecovery(deadline), args, in, out, diagnostics)
}

func runPreservedProfileObservationDeadline(args []string, in io.Reader, out, diagnostics io.Writer, until time.Time) int {
	return recoverycommand.RunObserve(preservedDeadlineRecovery(until), args, in, out, diagnostics)
}

func runPreservedProfileDiscoveryDeadline(args []string, in io.Reader, out, diagnostics io.Writer, until time.Time) int {
	return recoverycommand.RunDiscover(preservedDeadlineRecovery(until), args, in, out, diagnostics)
}

type preservedCommandInput struct {
	io.Reader
	deadline time.Time
	calls    int
	failure  bool
}

func (r *preservedCommandInput) SetReadDeadline(deadline time.Time) error {
	r.deadline, r.calls = deadline, r.calls+1
	if r.failure {
		return errors.New("private input failure")
	}
	return nil
}

type preservedCommandOutput struct {
	bytes.Buffer
	deadline time.Time
	calls    int
	failure  bool
}

func (w *preservedCommandOutput) SetWriteDeadline(deadline time.Time) error {
	w.deadline, w.calls = deadline, w.calls+1
	if w.failure {
		return errors.New("private output failure")
	}
	return nil
}

func preservedCommandArgs() []string {
	return []string{"--profile", "synthetic", "--profile-root", "/private/tmp/Farol Dev/farol-state/go-core", "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
}

type preservedCommandUntouched struct{}

func (preservedCommandUntouched) Read([]byte) (int, error) { panic("unexpected input") }

func (preservedCommandUntouched) Write([]byte) (int, error) { panic("unexpected output") }

func (preservedCommandUntouched) Close() error { panic("unexpected caller stream close") }

func TestPreservedProfileCommandRejectsArgumentsAndNamespaceBeforeIO(t *testing.T) {
	cases := [][]string{nil, {"--profile"}, append(preservedCommandArgs(), "--deadline", "5000")}
	for index, value := range map[int]string{0: "--unknown", 2: "--profile", 5: "01", 7: "0", 9: "wrong-build"} {
		args := preservedCommandArgs()
		args[index] = value
		cases = append(cases, args)
	}
	for _, root := range []string{
		"/private/tmp/Farol/farol-state/go-core",
		"/private/tmp/Farol/farol-state/go-core",
		"/private/tmp/Farol Dev copy/farol-state/go-core",
		"/private/tmp/Farol Dev/go-core",
		"/private/tmp/Farol Dev/farol-state/../farol-state/go-core",
	} {
		args := preservedCommandArgs()
		args[3] = root
		cases = append(cases, args)
	}
	for _, args := range cases {
		var diagnostics bytes.Buffer
		if code := runPreservedProfilePreparation(args, preservedCommandUntouched{}, preservedCommandUntouched{}, &diagnostics); code != 2 {
			t.Fatal("invalid argument/namespace admitted", code)
		}
	}
	var diagnostics bytes.Buffer
	if code := boot.Run([]string{"prepare-preserved-recovery"}, preservedCommandUntouched{}, preservedCommandUntouched{}, &diagnostics); code != 2 || diagnostics.Len() != 0 {
		t.Fatal("Run did not dispatch private preparation", code, diagnostics.String())
	}
}

func TestPreservedProfileCommandRejectsUnboundedOrFailedStreamsBeforeRead(t *testing.T) {
	for _, fault := range []string{"input-unsupported", "output-unsupported", "read-deadline", "write-deadline"} {
		t.Run(fault, func(t *testing.T) {
			r := &preservedCommandInput{Reader: preservedCommandUntouched{}, failure: fault == "read-deadline"}
			w := &preservedCommandOutput{failure: fault == "write-deadline"}
			var in io.Reader = r
			var out io.Writer = w
			if fault == "input-unsupported" {
				in = preservedCommandUntouched{}
			}
			if fault == "output-unsupported" {
				out = preservedCommandUntouched{}
			}
			var diagnostics bytes.Buffer
			if code := runPreservedProfilePreparation(preservedCommandArgs(), in, out, &diagnostics); code != 2 || w.Len() != 0 {
				t.Fatal("unsupported stream reached preparation", code)
			}
		})
	}
}

func TestPreservedProfileCommandRejectsMalformedFramesBeforeEffects(t *testing.T) {
	cases := []string{
		"", "{}", "{\n", "null\n", "[]\n", "{} {}\n",
		"{\"unknown\":true}\n", "{\"InstalledPreserved\":true}\n",
		"{\"OwnerID\":\"one\",\"OwnerID\":\"two\"}\n",
		"{\"OwnerID\":\"one\",\"ownerid\":\"two\"}\n",
		"{\"Selection\":{\"Next\":{\"profileId\":\"other\"}}}\n",
		"{\"Selection\":{\"Next\":{\"ProfileID\":\"a\",\"ProfileID\":\"b\"}}}\n",
		"{\"Selection\":{\"Next\":{\"Unexpected\":true}}}\n",
		"{\"Mutations\":[{\"binding\":{}}]}\n",
		"{\"Mutations\":[{\"Binding\":{\"Identity\":{\"operationId\":\"other\"}}}]}\n",
		"{\"Profile\":null}\n", "{\"Profile\":{\"ProfileID\":\"synthetic\"}}\n",
		"{\"Profile\":{\"Root\":\"/private/tmp/private-path\"}}\n",
		"{\"Profile\":{\"Device\":1}}\n", "{\"Profile\":{\"Inode\":2}}\n",
		strings.Repeat(" ", 65537) + "\n", strings.Repeat("x", 65539) + "\n",
	}
	for n, raw := range cases {
		r := &preservedCommandInput{Reader: strings.NewReader(raw)}
		var w preservedCommandOutput
		var diagnostics bytes.Buffer
		deadline := time.Now().Add(time.Second)
		if code := runPreservedProfilePreparationDeadline(preservedCommandArgs(), r, &w, &diagnostics, deadline); code != 2 || w.Len() != 0 || diagnostics.Len() != 0 {
			t.Fatal("malformed frame reached preparation", n, code)
		}
		if r.calls != 1 || w.calls != 1 || r.deadline != deadline || w.deadline != deadline {
			t.Fatal("original stream deadline changed", n)
		}
	}
	// Each selected digest is exactly 32 bytes. Before the length check, every
	// malformed variant but 256 and -1 decoded and went on to be refused later,
	// with exit 1 and the preparation diagnostic.
	for _, frame := range preservedSelectionDigests {
		for _, variant := range malformedDigestVariants {
			raw := withMalformedDigest(t, frame.raw, frame.key, preservedSelectionDigest, variant) + "\n"
			r := &preservedCommandInput{Reader: strings.NewReader(raw)}
			var w preservedCommandOutput
			var diagnostics bytes.Buffer
			deadline := time.Now().Add(time.Second)
			if code := runPreservedProfilePreparationDeadline(preservedCommandArgs(), r, &w, &diagnostics, deadline); code != 2 || w.Len() != 0 || diagnostics.Len() != 0 || r.deadline != deadline || w.deadline != deadline {
				t.Errorf("%s %s: exit %d, %q, %q", frame.key, variant, code, w.String(), diagnostics.String())
			}
		}
	}
}

// preservedSelectionDigest is nonzero and ends in zero, so its truncated and
// null-element variants decoded as itself before the length check.
var preservedSelectionDigest = [32]byte{7}

// preservedSelectionDigests place it in each digest of a preserved selection.
var preservedSelectionDigests = []struct{ key, raw string }{
	{"AccessDigest", `{"AccessDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}`},
	{"HandoffDigest", `{"Selection":{"HandoffDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
	{"LifecycleDigest", `{"Selection":{"LifecycleDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
	{"ResultsDigest", `{"Selection":{"ResultsDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`},
}

type preservedCommandLateInput struct{ until time.Time }

func (r preservedCommandLateInput) Read(b []byte) (int, error) {
	time.Sleep(time.Until(r.until) + time.Millisecond)
	return copy(b, "{}\n"), nil
}

func TestPreservedProfileCommandExpiredDeadlineCannotBecomeInputOrSuccess(t *testing.T) {
	for _, lateRead := range []bool{false, true} {
		deadline := time.Now().Add(-time.Second)
		var in io.Reader = preservedCommandUntouched{}
		if lateRead {
			deadline = time.Now().Add(20 * time.Millisecond)
			in = &preservedCommandInput{Reader: preservedCommandLateInput{deadline}}
		}
		var out preservedCommandOutput
		var diagnostics bytes.Buffer
		code := runPreservedProfilePreparationDeadline(preservedCommandArgs(), in, &out, &diagnostics, deadline)
		if code != 1 || out.Len() != 0 || diagnostics.String() != "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n" {
			t.Fatal("expired budget was not safely refused", code, diagnostics.String())
		}
	}
}

// preservedCommandEntries are the three preserved-profile commands through
// their real deadline seams, with the diagnostic each prints on exit 1.
var preservedCommandEntries = []struct {
	name       string
	run        func([]string, io.Reader, io.Writer, io.Writer, time.Time) int
	diagnostic string
}{
	{"prepare-preserved-recovery", runPreservedProfilePreparationDeadline, "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
	{"observe-preserved-profile", runPreservedProfileObservationDeadline, "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"},
	{"discover-preserved-profile", runPreservedProfileDiscoveryDeadline, "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"},
}

// preservedOwnerBindingFrame is a selection frame of n copies of the zero
// owner binding, each without its key, digest and the four Identity fields the
// host codec may omit, so 129 of them still fit one 65537-byte frame.
// connector false also drops each binding's Connector.
func preservedOwnerBindingFrame(t *testing.T, n int, connector bool) string {
	t.Helper()
	canonical, err := json.Marshal(domainrecovery.ComputerOwnerRecord{})
	if err != nil {
		t.Fatal(err)
	}
	var record map[string]any
	if err := json.Unmarshal(canonical, &record); err != nil {
		t.Fatal(err)
	}
	binding := record["Binding"].(map[string]any)
	for _, key := range []string{"SessionID", "TaskID", "TaskEpoch", "ParticipantID"} {
		delete(binding["Identity"].(map[string]any), key)
	}
	if !connector {
		delete(binding, "Connector")
	}
	mutations := make([]any, n)
	for i := range mutations {
		mutations[i] = map[string]any{"Binding": binding}
	}
	raw, err := json.Marshal(map[string]any{"Mutations": mutations})
	if err != nil {
		t.Fatal(err)
	}
	return string(raw) + "\n"
}

// ADR-0003 C2 pins. The preparation alone correlates each selected owner
// binding with its exact wire form and caps the selection at 128 mutations
// before any effect, exiting 2 silently; the observation entries take the
// same frames on to their selection rules and exit 1 with their diagnostic.
// Every frame is read whole under the one original deadline and nothing is
// written; the selection rules refuse before the profile is qualified.
func TestPreservedProfileCommandClassifiesSelectionRefusalsByEntry(t *testing.T) {
	frames := []struct {
		name string
		raw  string
		want map[string]int
	}{
		{"128-canonical-bindings", preservedOwnerBindingFrame(t, 128, true), map[string]int{"prepare-preserved-recovery": 1, "observe-preserved-profile": 1, "discover-preserved-profile": 1}},
		{"129-canonical-bindings", preservedOwnerBindingFrame(t, 129, true), map[string]int{"prepare-preserved-recovery": 2, "observe-preserved-profile": 1, "discover-preserved-profile": 1}},
		{"omitted-connector", preservedOwnerBindingFrame(t, 1, false), map[string]int{"prepare-preserved-recovery": 2, "observe-preserved-profile": 1, "discover-preserved-profile": 1}},
	}
	for _, frame := range frames {
		if len(frame.raw) > 65537 {
			t.Fatal("frame exceeds the request limit", frame.name, len(frame.raw))
		}
		for _, entry := range preservedCommandEntries {
			t.Run(frame.name+"/"+entry.name, func(t *testing.T) {
				reader := strings.NewReader(frame.raw)
				r := &preservedCommandInput{Reader: reader}
				var w preservedCommandOutput
				var diagnostics bytes.Buffer
				until := time.Now().Add(time.Minute)
				code := entry.run(preservedCommandArgs(), r, &w, &diagnostics, until)
				want := frame.want[entry.name]
				wantDiagnostic := ""
				if want == 1 {
					wantDiagnostic = entry.diagnostic
				}
				if code != want || w.Len() != 0 || diagnostics.String() != wantDiagnostic {
					t.Fatalf("exit %d, stdout %q, diagnostics %q; want %d and %q", code, w.String(), diagnostics.String(), want, wantDiagnostic)
				}
				if r.calls != 1 || w.calls != 1 || r.deadline != until || w.deadline != until || reader.Len() != 0 {
					t.Fatal("frame was not read whole under the original deadline", r.calls, w.calls, reader.Len())
				}
			})
		}
	}
}

// B-C2-HANDOFF, pinned as it is, not fixed: the preserved selection decoder
// requires no field to be present, so a selection that omits HandoffDigest
// decodes as a zero digest and travels on to the selection rules (exit 1),
// while the same digest present with 31 bytes is refused as a frame (exit 2).
func TestPreservedProfileCommandAdmitsAnOmittedHandoffDigest(t *testing.T) {
	selected := preservedProfileInspectionInput{OwnerID: "owner", ComputerID: "computer", AccessDigest: preservedSelectionDigest}
	selected.Selection.HandoffDigest, selected.Selection.LifecycleDigest, selected.Selection.ResultsDigest = preservedSelectionDigest, preservedSelectionDigest, preservedSelectionDigest
	raw, err := json.Marshal(selected)
	if err != nil {
		t.Fatal(err)
	}
	var frame, selection map[string]json.RawMessage
	if err := json.Unmarshal(raw, &frame); err != nil || json.Unmarshal(frame["Selection"], &selection) != nil {
		t.Fatal("fixture JSON", err)
	}
	if _, ok := selection["HandoffDigest"]; !ok {
		t.Fatal("fixture selection lacks HandoffDigest")
	}
	delete(selection, "HandoffDigest")
	if frame["Selection"], err = json.Marshal(selection); err != nil {
		t.Fatal(err)
	}
	omitted, err := json.Marshal(frame)
	if err != nil {
		t.Fatal(err)
	}
	truncated := withMalformedDigest(t, string(raw), "HandoffDigest", preservedSelectionDigest, "truncated")
	for _, c := range []struct {
		name, raw  string
		code       int
		diagnostic string
	}{
		{"omitted", string(omitted) + "\n", 1, "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
		{"truncated", truncated + "\n", 2, ""},
	} {
		r := &preservedCommandInput{Reader: strings.NewReader(c.raw)}
		var w preservedCommandOutput
		var diagnostics bytes.Buffer
		if code := runPreservedProfilePreparationDeadline(preservedCommandArgs(), r, &w, &diagnostics, time.Now().Add(time.Minute)); code != c.code || w.Len() != 0 || diagnostics.String() != c.diagnostic {
			t.Fatalf("%s HandoffDigest: exit %d, %q; want %d, %q", c.name, code, diagnostics.String(), c.code, c.diagnostic)
		}
	}
}

// malformedDigestVariants name the JSON arrays for a [32]byte that are not
// exactly 32 integers from 0 to 255. encoding/json alone decodes the excess
// variants as the digest itself, and the truncated and null ones too whenever
// the digest's last byte is zero.
var malformedDigestVariants = []string{"excess-0", "excess-255", "truncated", "null-element", "256", "negative"}

// withMalformedDigest rewrites the one JSON array of d after "key": in raw as
// the named malformed variant.
func withMalformedDigest(t *testing.T, raw, key string, d [32]byte, variant string) string {
	t.Helper()
	elements := make([]string, len(d))
	for i, b := range d {
		elements[i] = strconv.Itoa(int(b))
	}
	changed := append([]string(nil), elements...)
	switch variant {
	case "excess-0":
		changed = append(changed, "0")
	case "excess-255":
		changed = append(changed, "255")
	case "truncated":
		changed = changed[:len(changed)-1]
	case "null-element":
		changed[len(changed)-1] = "null"
	case "256":
		changed[len(changed)-1] = "256"
	case "negative":
		changed[len(changed)-1] = "-1"
	default:
		t.Fatal("unknown digest variant", variant)
	}
	exact := `"` + key + `":[` + strings.Join(elements, ",") + "]"
	if strings.Count(raw, exact) != 1 {
		t.Fatalf("%s is not one exact digest in %s", key, raw)
	}
	return strings.Replace(raw, exact, `"`+key+`":[`+strings.Join(changed, ",")+"]", 1)
}
