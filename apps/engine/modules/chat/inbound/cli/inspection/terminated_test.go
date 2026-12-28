package inspection

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/legrch/farol/pkg/ipc"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

// selection is an admissible selection, its flags and its stdin bytes. These
// are validated-shape metadata values, not native storage or live origin
// evidence.
func selection(t *testing.T) ([]string, []byte, store.TerminatedProfileInput) {
	t.Helper()
	profile := recovery.RecoveryProfile{ProfileID: "profile", Root: "/synthetic/profile", Device: 11, Inode: 12}
	parent := journal.Root{Device: 11, Inode: 12, OwnerUID: 20}
	root := journal.Root{Device: 11, Inode: 13, OwnerUID: 20}
	b := handoff.Binding{ProfileID: profile.ProfileID, BackendGeneration: "current", BuildID: build, HostLifetimeID: "host", ChildLaunchID: "child", ParentRoot: parent, ChatRoot: root}
	selected := store.TerminatedProfileInput{Publication: handoff.Publication{Binding: b, HandoffID: "original", ReceiptDigest: [32]byte{3}}, KnownACKDigest: [32]byte{4}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{5}, Mutations: make([]recovery.ComputerSettledRecord, 2)}
	raw, err := json.Marshal(selected)
	if err != nil {
		t.Fatal(err)
	}
	selected.Profile = profile
	if !rules.Terminated(selected) {
		t.Fatal("fixture selection is not admissible")
	}
	args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", build}
	return args, raw, selected
}

// terminatedWith returns the dependencies whose Terminated runs inspect.
func terminatedWith(inspect func(context.Context, store.TerminatedProfileInput, func(recovery.TerminatedProfileInspection) error) error) Dependencies {
	d := dependencies()
	if inspect != nil {
		d.Terminated = func(ctx context.Context, q inspection.TerminatedQuery) (*inspection.TerminatedResult, error) {
			if err := inspect(ctx, q.Input, q.Visit); err != nil {
				return nil, err
			}
			return &inspection.TerminatedResult{}, nil
		}
	}
	return d
}

// malformedDigests name the JSON arrays for a [32]byte that are not exactly 32
// integers from 0 to 255. encoding/json alone decodes the excess variants as
// the digest itself, and the truncated and null ones too whenever the digest's
// last byte is zero.
var malformedDigests = []string{"excess-0", "excess-255", "truncated", "null-element", "256", "negative"}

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

type readFailure struct{}

func (readFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

func TestTerminatedInvalidBeforeNativeIO(t *testing.T) {
	args, valid, _ := selection(t)
	refuse := func(context.Context, store.TerminatedProfileInput, func(recovery.TerminatedProfileInspection) error) error {
		t.Fatal("invalid selection reached native")
		return nil
	}
	for _, raw := range []string{"", `{`, `{"Unknown":true}`, `{"Profile":{"ProfileID":"other"}}`, `{"OwnerID":"one","OwnerID":"two"}`, `{} {}`, string(bytes.Repeat([]byte(" "), 65537)), `{"Publication":{"Binding":{"profileid":"other"}}}`} {
		var out, diagnostic bytes.Buffer
		code := RunTerminated(terminatedWith(refuse), args, strings.NewReader(raw), &out, &diagnostic)
		if code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
			t.Fatal(code, out.String(), diagnostic.String())
		}
	}
	for _, kind := range []string{"flags", "nil-input", "nil-output", "nil-observer", "nil-rules", "read-error"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			a := args
			var in io.Reader = bytes.NewReader(valid)
			var sink io.Writer = &out
			d := terminatedWith(refuse)
			d.Now = func() time.Time { t.Fatal("the deadline started before parsing finished"); return time.Time{} }
			switch kind {
			case "flags":
				a = append([]string(nil), args...)
				a[len(a)-1] = "other-build"
			case "nil-input":
				in = nil
			case "nil-output":
				sink = nil
			case "nil-observer":
				d.Terminated = nil
			case "nil-rules":
				d.Admissible = nil
			case "read-error":
				in = readFailure{}
			}
			if code := RunTerminated(d, a, in, sink, &diagnostic); code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
				t.Fatal(code, diagnostic.String())
			}
		})
	}
	// Each digest is exactly 32 bytes. The fixture's digests are nonzero and end
	// in zero, so before the length check every malformed variant but 256 and
	// -1 decoded as the valid selection and reached native.
	_, _, selected := selection(t)
	for key, d := range map[string][32]byte{"ReceiptDigest": selected.Publication.ReceiptDigest, "KnownACKDigest": selected.KnownACKDigest, "AccessDigest": selected.AccessDigest} {
		if d == ([32]byte{}) || d[31] != 0 {
			t.Fatal("fixture digest must be nonzero and end in zero", key)
		}
		for _, variant := range malformedDigests {
			raw := withMalformedDigest(t, string(valid), key, d, variant)
			var out, diagnostic bytes.Buffer
			reached := false
			code := RunTerminated(terminatedWith(func(context.Context, store.TerminatedProfileInput, func(recovery.TerminatedProfileInspection) error) error {
				reached = true
				return nil
			}), args, strings.NewReader(raw), &out, &diagnostic)
			if code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" || reached {
				t.Errorf("%s %s: exit %d, %q, %q, reached native %v", key, variant, code, out.String(), diagnostic.String(), reached)
			}
		}
	}
}

func TestTerminatedKnownCompletionBeforeDisclosure(t *testing.T) {
	args, raw, selected := selection(t)
	for _, kind := range []string{"success", "pre-refusal", "late-recheck", "missing-visitor", "duplicate-visitor", "write-error", "short-write"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			sink := &writer{answer: func(p []byte) (int, error) { return out.Write(p) }}
			switch kind {
			case "write-error":
				sink.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
			case "short-write":
				sink.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
			}
			completed := false
			code := RunTerminated(terminatedWith(func(ctx context.Context, got store.TerminatedProfileInput, visit func(recovery.TerminatedProfileInspection) error) error {
				if !reflect.DeepEqual(got, selected) {
					t.Fatal("original selection changed")
				}
				deadline, ok := ctx.Deadline()
				if !ok || time.Until(deadline) <= 0 || time.Until(deadline) > 5*time.Second {
					t.Fatal("missing original bounded observation")
				}
				if kind == "pre-refusal" {
					return errors.New("synthetic refusal")
				}
				if kind != "missing-visitor" {
					v := recovery.TerminatedProfileInspection{Scope: journal.Scope{ProfileID: selected.Profile.ProfileID, BackendGeneration: selected.Publication.Binding.BackendGeneration}, HandoffSteps: 3, HandoffDigest: [32]byte{1}, LifecycleDigest: [32]byte{2}, ResultClaimDigest: [32]byte{3}}
					if err := visit(v); err != nil {
						return err
					}
					if len(sink.writes) != 0 {
						t.Fatal("output disclosed before final original checks/Close")
					}
					if kind == "duplicate-visitor" {
						return visit(v)
					}
				}
				completed = true
				if kind == "late-recheck" {
					return errors.New("synthetic final check/Close failed")
				}
				return nil
			}), args, bytes.NewReader(raw), sink, &diagnostic)
			if kind != "success" {
				want := "TERMINATED_PROFILE_INSPECTION_REFUSED\n"
				if kind == "write-error" || kind == "short-write" {
					want = "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED\n"
				}
				if code != 1 || out.Len() != 0 || diagnostic.String() != want {
					t.Fatal("refusal/late/lost output became success", kind, code, out.String(), diagnostic.String())
				}
				return
			}
			var result terminated
			if code != 0 || !completed || json.Unmarshal(out.Bytes(), &result) != nil || result.Schema != "farol-terminated-profile-inspection/1" || result.BuildID != build || result.ProfileID != selected.Profile.ProfileID || result.RecoveryAuthorized || len(result.Retained) != 2 || strings.Contains(out.String(), selected.Profile.Root) || strings.Contains(out.String(), "Receipt") {
				t.Fatal("metadata contract changed", code, out.String())
			}
		})
	}
}

// observation is a fully populated visitor value and the exact line the
// command writes for it under selected.
func observation(selected store.TerminatedProfileInput) (recovery.TerminatedProfileInspection, string) {
	v := recovery.TerminatedProfileInspection{Scope: journal.Scope{ProfileID: selected.Profile.ProfileID, BackendGeneration: "generation"},
		Computer: recovery.RecoveryRoot{Path: "/private/computer", Device: 21, Inode: 22}, Chat: recovery.RecoveryRoot{Path: "/private/chat", Device: 23, Inode: 24}, Task: recovery.RecoveryRoot{Path: "/private/task", Device: 25, Inode: 26},
		Access: recovery.ComputerAccessInspection{Digest: [32]byte{0xaa}}, HandoffDigest: [32]byte{0xbb}, HandoffSteps: 7, LifecycleDigest: [32]byte{0xcc}, ResultClaimDigest: [32]byte{0xdd}}
	v.Retained.Retained = [2]recovery.ComputerRetainedRecord{{Key: "first.json", SHA256: "11"}, {Key: "second.json", SHA256: "22"}}
	digest := func(b byte) string { return fmt.Sprintf("%02x", b) + strings.Repeat("00", 31) }
	return v, `{"schema":"farol-terminated-profile-inspection/1","inspectionBuildId":` + strconv.Quote(build) + `,"profileId":` + strconv.Quote(selected.Profile.ProfileID) +
		`,"profileRoot":{"device":"` + strconv.FormatUint(selected.Profile.Device, 10) + `","inode":"` + strconv.FormatUint(selected.Profile.Inode, 10) + `"}` +
		`,"computerRoot":{"device":"21","inode":"22"},"chatRoot":{"device":"23","inode":"24"},"taskRoot":{"device":"25","inode":"26"},"observedChatGeneration":"generation"` +
		`,"chatHandoffSha256":"` + digest(0xbb) + `","chatLifecycleSha256":"` + digest(0xcc) + `","computerAccessSha256":"` + digest(0xaa) + `","emptyResultClaimSha256":"` + digest(0xdd) +
		`","emptyHandoffSteps":7,"retainedMutationResults":[{"key":"first.json","sha256":"11"},{"key":"second.json","sha256":"22"}],"recoveryAuthorized":false}` + "\n"
}

// inspect-terminated-profile: the deadline is exactly 5 s from the call; the
// visitor accepts one value inside it, and the line is written once, whole,
// only after the observation returned. A visitor after the deadline, or an
// observation that returns after it, exits 1 with
// TERMINATED_PROFILE_INSPECTION_REFUSED and writes nothing. A short or failed
// write, or a whole one that returns at or after the deadline, exits 1 with
// TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED.
func TestTerminatedOutputBoundaries(t *testing.T) {
	args, raw, selected := selection(t)
	for _, kind := range []string{"exact", "short", "vanished", "late-write", "deadline-write", "late-visitor", "late-observation"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				value, line := observation(selected)
				out := &writer{}
				switch kind {
				case "short":
					out.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
				case "vanished":
					out.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
				case "late-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(6 * time.Second); return len(p), nil }
				case "deadline-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(5 * time.Second); return len(p), nil }
				}
				var diagnostics bytes.Buffer
				started := time.Now()
				var visited error
				code := RunTerminated(terminatedWith(func(ctx context.Context, _ store.TerminatedProfileInput, visit func(recovery.TerminatedProfileInspection) error) error {
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(5*time.Second)) {
						t.Errorf("deadline %v, want %v", deadline, started.Add(5*time.Second))
					}
					if kind == "late-visitor" {
						time.Sleep(5*time.Second + time.Millisecond)
					}
					visited = visit(value)
					if len(out.writes) != 0 {
						t.Error("line written inside the visitor")
					}
					if kind == "late-observation" {
						time.Sleep(5*time.Second + time.Millisecond)
					}
					return visited
				}), args, bytes.NewReader(raw), out, &diagnostics)
				want := map[string]struct {
					code        int
					writes      int
					diagnostics string
				}{
					"exact":            {0, 1, ""},
					"late-write":       {1, 1, "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"deadline-write":   {1, 1, "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"short":            {1, 1, "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"vanished":         {1, 1, "TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"late-visitor":     {1, 0, "TERMINATED_PROFILE_INSPECTION_REFUSED\n"},
					"late-observation": {1, 0, "TERMINATED_PROFILE_INSPECTION_REFUSED\n"},
				}[kind]
				if code != want.code || len(out.writes) != want.writes || diagnostics.String() != want.diagnostics {
					t.Fatalf("exit %d, writes %d, diagnostics %q", code, len(out.writes), diagnostics.String())
				}
				if (kind == "late-visitor") != (visited != nil) {
					t.Fatalf("visitor answered %v", visited)
				}
				if want.writes == 1 && string(out.writes[0]) != line {
					t.Fatalf("line changed:\n got %q\nwant %q", out.writes[0], line)
				}
			})
		})
	}
}

// The clock reaches the deadline while the observation runs and the
// context's own timer has not fired: before the visitor, the visitor refuses
// the value; after it, the observation is late. Either way nothing is
// written and the command exits 1 with TERMINATED_PROFILE_INSPECTION_REFUSED.
func TestTerminatedRefusesAnObservationPastTheDeadlineOnTheClock(t *testing.T) {
	args, raw, selected := selection(t)
	for _, kind := range []string{"before-visitor", "after-visitor"} {
		t.Run(kind, func(t *testing.T) {
			value, _ := observation(selected)
			started := time.Now()
			now := started
			var visited error
			d := terminatedWith(func(ctx context.Context, _ store.TerminatedProfileInput, visit func(recovery.TerminatedProfileInspection) error) error {
				if kind == "before-visitor" {
					now = started.Add(TerminatedTimeout)
				}
				visited = visit(value)
				if kind == "after-visitor" {
					now = started.Add(TerminatedTimeout)
				}
				if ctx.Err() != nil {
					t.Fatal("the context's timer fired; the clock is not what is tested")
				}
				return visited
			})
			d.Now = func() time.Time { return now }
			out := &writer{}
			var diagnostics bytes.Buffer
			if code := RunTerminated(d, args, bytes.NewReader(raw), out, &diagnostics); code != 1 || len(out.writes) != 0 || diagnostics.String() != "TERMINATED_PROFILE_INSPECTION_REFUSED\n" {
				t.Fatalf("exit %d, writes %d, diagnostics %q", code, len(out.writes), diagnostics.String())
			}
			if (kind == "before-visitor") != (visited != nil) {
				t.Fatalf("visitor answered %v", visited)
			}
		})
	}
}

// The selection decoder applies ipc.CanonicalFields and ipc.ExactByteArrays,
// not ipc.PresentFields. An absent top-level field decodes as its zero value
// and the input rules refuse it (exit 2, INPUT_INVALID, nothing reaches
// native). An absent field the input rules do not judge decodes as zero and
// reaches native: both owner UIDs of the publication's roots, or a
// mutation's whole binding.
func TestTerminatedAbsentSelectionFields(t *testing.T) {
	args, valid, _ := selection(t)
	without := func(t *testing.T, remove func(map[string]any)) string {
		t.Helper()
		var object map[string]any
		if err := json.Unmarshal(valid, &object); err != nil {
			t.Fatal(err)
		}
		remove(object)
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	path := func(object map[string]any, keys ...string) map[string]any {
		for _, key := range keys {
			object = object[key].(map[string]any)
		}
		return object
	}
	for _, c := range []struct {
		name    string
		remove  func(map[string]any)
		reaches bool
	}{
		{"Profile", func(o map[string]any) { delete(o, "Profile") }, true},
		{"Publication", func(o map[string]any) { delete(o, "Publication") }, false},
		{"KnownACKDigest", func(o map[string]any) { delete(o, "KnownACKDigest") }, false},
		{"OwnerID", func(o map[string]any) { delete(o, "OwnerID") }, false},
		{"ComputerID", func(o map[string]any) { delete(o, "ComputerID") }, false},
		{"AccessDigest", func(o map[string]any) { delete(o, "AccessDigest") }, false},
		{"Mutations", func(o map[string]any) { delete(o, "Mutations") }, false},
		{"Publication.ReceiptDigest", func(o map[string]any) { delete(path(o, "Publication"), "ReceiptDigest") }, false},
		{"Publication.HandoffID", func(o map[string]any) { delete(path(o, "Publication"), "HandoffID") }, false},
		{"Binding.ParentRoot", func(o map[string]any) { delete(path(o, "Publication", "Binding"), "ParentRoot") }, false},
		{"Binding.OwnerUIDs", func(o map[string]any) {
			delete(path(o, "Publication", "Binding", "ParentRoot"), "OwnerUID")
			delete(path(o, "Publication", "Binding", "ChatRoot"), "OwnerUID")
		}, true},
		{"Mutations.Binding", func(o map[string]any) { delete(o["Mutations"].([]any)[0].(map[string]any), "Binding") }, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out, diagnostics bytes.Buffer
			reached := false
			code := RunTerminated(terminatedWith(func(context.Context, store.TerminatedProfileInput, func(recovery.TerminatedProfileInspection) error) error {
				reached = true
				return errors.New("synthetic refusal")
			}), args, strings.NewReader(without(t, c.remove)), &out, &diagnostics)
			if c.reaches {
				if code != 1 || !reached || out.Len() != 0 || diagnostics.String() != "TERMINATED_PROFILE_INSPECTION_REFUSED\n" {
					t.Fatalf("exit %d, reached %v, %q", code, reached, diagnostics.String())
				}
				return
			}
			if code != 2 || reached || out.Len() != 0 || diagnostics.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
				t.Fatalf("exit %d, reached %v, %q", code, reached, diagnostics.String())
			}
		})
	}
}

func TestNewTerminatedNamesTheCommand(t *testing.T) {
	if command := NewTerminated(dependencies()); command.Name != TerminatedName || TerminatedName != "inspect-terminated-profile" {
		t.Fatal(command.Name)
	}
}

// requirePinned requires raw to be exactly the bytes of want, to be read back
// by decode as want, and to be refused with one field more.
func requirePinned[T any](t *testing.T, decode func([]byte, *T) bool, raw string, want T) {
	t.Helper()
	var got T
	if !decode([]byte(raw), &got) || !reflect.DeepEqual(got, want) {
		t.Fatalf("decoded %+v\nwant %+v", got, want)
	}
	if encoded, err := json.Marshal(want); err != nil || string(encoded) != raw {
		t.Fatalf("changed bytes: %v\n got %s\nwant %s", err, encoded, raw)
	}
	var refused T
	if decode([]byte(`{"Other":1,`+raw[1:]), &refused) {
		t.Fatal("unknown field accepted")
	}
}

// The selection inspect-terminated-profile reads from stdin, every field set.
// Its names and order are input bytes.
func TestTerminatedSelectionBytesArePinned(t *testing.T) {
	requirePinned(t, ipc.Decode[store.TerminatedProfileInput], `{"Profile":{"ProfileID":"profile","Root":"/profile","Device":11,"Inode":12},"Publication":{"Binding":{"ProfileID":"b-profile","BackendGeneration":"b-backend","BuildID":"b-build","HostLifetimeID":"b-host","ChildLaunchID":"b-child","ParentRoot":{"Device":21,"Inode":22,"OwnerUID":23},"ChatRoot":{"Device":24,"Inode":25,"OwnerUID":26}},"HandoffID":"handoff","ReceiptDigest":[1,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,101]},"KnownACKDigest":[2,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,102],"OwnerID":"owner","ComputerID":"computer","AccessDigest":[3,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,103],"Mutations":[{"Key":"key","SHA256":"sha","Binding":{"Identity":{"OperationID":"m-operation","OwnerID":"m-owner","SessionID":"m-session","TaskID":"m-task","TaskEpoch":71,"ParticipantID":"m-participant","Scope":"m-scope","ProfileID":"m-profile","ComputerID":"m-computer"},"WorkspaceID":"workspace","RequestDigest":"request","ComputerGeneration":72,"RelativePath":"note.md","Connector":{"BuildID":"c-build","BackendGeneration":"c-backend","RuntimeID":"c-runtime","ConnectorGeneration":73,"SessionID":"c-session","TaskID":"c-task","ParticipantID":"c-participant","TurnID":"c-turn","CallID":"c-call","TaskEpoch":74,"Generation":75,"Operation":"c-operation"},"Scratch":{"RunID":"run","Root":"/scratch","Leaf":"leaf","RootIdentity":{"Device":"76","Inode":"77"},"ExpectedInventory":"inventory"}}}]}`, store.TerminatedProfileInput{
		Profile:        recovery.RecoveryProfile{ProfileID: "profile", Root: "/profile", Device: 11, Inode: 12},
		Publication:    handoff.Publication{Binding: handoff.Binding{ProfileID: "b-profile", BackendGeneration: "b-backend", BuildID: "b-build", HostLifetimeID: "b-host", ChildLaunchID: "b-child", ParentRoot: journal.Root{Device: 21, Inode: 22, OwnerUID: 23}, ChatRoot: journal.Root{Device: 24, Inode: 25, OwnerUID: 26}}, HandoffID: "handoff", ReceiptDigest: [32]byte{0: 1, 31: 101}},
		KnownACKDigest: [32]byte{0: 2, 31: 102}, OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{0: 3, 31: 103},
		Mutations: []recovery.ComputerSettledRecord{recovery.ComputerSettledRecord{Key: "key", SHA256: "sha", Binding: recovery.ComputerMutationBinding{Identity: recovery.ComputerMutationIdentity{OperationID: "m-operation", OwnerID: "m-owner", SessionID: "m-session", TaskID: "m-task", TaskEpoch: 71, ParticipantID: "m-participant", Scope: "m-scope", ProfileID: "m-profile", ComputerID: "m-computer"}, WorkspaceID: "workspace", RequestDigest: "request", ComputerGeneration: 72, RelativePath: "note.md",
			Connector: recovery.ComputerConnectorOrigin{BuildID: "c-build", BackendGeneration: "c-backend", RuntimeID: "c-runtime", ConnectorGeneration: 73, SessionID: "c-session", TaskID: "c-task", ParticipantID: "c-participant", TurnID: "c-turn", CallID: "c-call", TaskEpoch: 74, Generation: 75, Operation: "c-operation"},
			Scratch:   recovery.ComputerScratchBinding{RunID: "run", Root: "/scratch", Leaf: "leaf", RootIdentity: recovery.ComputerDirectoryIdentity{Device: "76", Inode: "77"}, ExpectedInventory: "inventory"}}}},
	})
}
