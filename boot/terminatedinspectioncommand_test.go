package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	chatport "github.com/legrch/farol/modules/chat/app/port"
)

func terminatedCommandSelection(t *testing.T) ([]string, []byte, terminatedProfileInspectionInput) {
	t.Helper()
	selected, _, _, _, _ := terminatedProfilePureFixture(false)
	profile := selected.Profile
	selected.Profile = ProfileBinding{}
	raw, err := json.Marshal(selected)
	if err != nil {
		t.Fatal(err)
	}
	selected.Profile = profile
	args := []string{"--profile", profile.ProfileID, "--profile-root", profile.Root, "--profile-device", strconv.FormatUint(profile.Device, 10), "--profile-inode", strconv.FormatUint(profile.Inode, 10), "--expected-build", BuildID}
	return args, raw, selected
}

func TestTerminatedInspectionCommandInvalidBeforeNativeIO(t *testing.T) {
	args, valid, _ := terminatedCommandSelection(t)
	for _, raw := range []string{"", `{`, `{"Unknown":true}`, `{"Profile":{"ProfileID":"other"}}`, `{"OwnerID":"one","OwnerID":"two"}`, `{} {}`, string(bytes.Repeat([]byte(" "), 65537)), `{"Publication":{"Binding":{"profileid":"other"}}}`} {
		var out, diagnostic bytes.Buffer
		code := runTerminatedProfileInspection(args, strings.NewReader(raw), &out, &diagnostic, func(context.Context, terminatedProfileInspectionInput, func(terminatedProfileInspection) error) error {
			t.Fatal("invalid selection reached native")
			return nil
		})
		if code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
			t.Fatal(code, out.String(), diagnostic.String())
		}
	}
	for _, kind := range []string{"flags", "nil-input", "nil-output", "nil-observer", "read-error"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			a := args
			var in io.Reader = bytes.NewReader(valid)
			var sink io.Writer = &out
			inspect := func(context.Context, terminatedProfileInspectionInput, func(terminatedProfileInspection) error) error {
				t.Fatal("invalid adapter reached native")
				return nil
			}
			switch kind {
			case "flags":
				a = append([]string(nil), args...)
				a[len(a)-1] = "other-build"
			case "nil-input":
				in = nil
			case "nil-output":
				sink = nil
			case "nil-observer":
				inspect = nil
			case "read-error":
				in = terminatedCommandReadFailure{}
			}
			if code := runTerminatedProfileInspection(a, in, sink, &diagnostic, inspect); code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
				t.Fatal(code, diagnostic.String())
			}
		})
	}
	// Each digest is exactly 32 bytes. The fixture's digests are nonzero and end
	// in zero, so before the length check every malformed variant but 256 and
	// -1 decoded as the valid selection and reached native.
	_, _, selected := terminatedCommandSelection(t)
	for key, d := range map[string][32]byte{"ReceiptDigest": selected.Publication.ReceiptDigest, "KnownACKDigest": selected.KnownACKDigest, "AccessDigest": selected.AccessDigest} {
		if d == ([32]byte{}) || d[31] != 0 {
			t.Fatal("fixture digest must be nonzero and end in zero", key)
		}
		for _, variant := range malformedDigestVariants {
			raw := withMalformedDigest(t, string(valid), key, d, variant)
			var out, diagnostic bytes.Buffer
			reached := false
			code := runTerminatedProfileInspection(args, strings.NewReader(raw), &out, &diagnostic, func(context.Context, terminatedProfileInspectionInput, func(terminatedProfileInspection) error) error {
				reached = true
				return nil
			})
			if code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" || reached {
				t.Errorf("%s %s: exit %d, %q, %q, reached native %v", key, variant, code, out.String(), diagnostic.String(), reached)
			}
		}
	}
	var out, diagnostic bytes.Buffer
	if code := Run([]string{"inspect-terminated-profile"}, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&out}, &diagnostic); code != 2 || out.Len() != 0 {
		t.Fatal("Run diagnostic dispatch failed", code)
	}
}

type terminatedCommandReadFailure struct{}

func (terminatedCommandReadFailure) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

type terminatedCommandWriteFailure struct{ short bool }

func (w terminatedCommandWriteFailure) Write(p []byte) (int, error) {
	if w.short {
		return len(p) - 1, nil
	}
	return 0, io.ErrClosedPipe
}

func TestTerminatedInspectionCommandKnownCompletionBeforeDisclosure(t *testing.T) {
	args, raw, selected := terminatedCommandSelection(t)
	for _, kind := range []string{"success", "pre-refusal", "late-recheck", "missing-visitor", "duplicate-visitor", "write-error", "short-write"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			var sink io.Writer = &out
			if kind == "write-error" || kind == "short-write" {
				sink = terminatedCommandWriteFailure{short: kind == "short-write"}
			}
			completed := false
			code := runTerminatedProfileInspection(args, bytes.NewReader(raw), sink, &diagnostic, func(ctx context.Context, got terminatedProfileInspectionInput, visit func(terminatedProfileInspection) error) error {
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
					v := terminatedProfileInspection{Scope: chatport.JournalScope{ProfileID: selected.Profile.ProfileID, BackendGeneration: selected.Publication.Binding.BackendGeneration}, HandoffSteps: 3, HandoffDigest: [32]byte{1}, LifecycleDigest: [32]byte{2}, ResultClaimDigest: [32]byte{3}}
					if err := visit(v); err != nil {
						return err
					}
					if out.Len() != 0 {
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
			})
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
			var result terminatedInspectionOutput
			if code != 0 || !completed || json.Unmarshal(out.Bytes(), &result) != nil || result.Schema != "farol-terminated-profile-inspection/1" || result.BuildID != BuildID || result.ProfileID != selected.Profile.ProfileID || result.RecoveryAuthorized || len(result.Retained) != 2 || strings.Contains(out.String(), selected.Profile.Root) || strings.Contains(out.String(), "Receipt") {
				t.Fatal("metadata contract changed", code, out.String())
			}
		})
	}
}

// terminatedCommandObservation is a fully populated visitor value and the
// exact line the command writes for it under selected.
func terminatedCommandObservation(selected terminatedProfileInspectionInput) (terminatedProfileInspection, string) {
	v := terminatedProfileInspection{Scope: chatport.JournalScope{ProfileID: selected.Profile.ProfileID, BackendGeneration: "generation"},
		Computer: NativeRoot{Path: "/private/computer", Device: 21, Inode: 22}, Chat: NativeRoot{Path: "/private/chat", Device: 23, Inode: 24}, Task: NativeRoot{Path: "/private/task", Device: 25, Inode: 26},
		Access: chatport.ComputerAccessInspection{Digest: [32]byte{0xaa}}, HandoffDigest: [32]byte{0xbb}, HandoffSteps: 7, LifecycleDigest: [32]byte{0xcc}, ResultClaimDigest: [32]byte{0xdd}}
	v.Retained.Retained = [2]chatport.ComputerRetainedRecord{{Key: "first.json", SHA256: "11"}, {Key: "second.json", SHA256: "22"}}
	digest := func(b byte) string { return fmt.Sprintf("%02x", b) + strings.Repeat("00", 31) }
	return v, `{"schema":"farol-terminated-profile-inspection/1","inspectionBuildId":` + strconv.Quote(BuildID) + `,"profileId":` + strconv.Quote(selected.Profile.ProfileID) +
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
// write exits 1 with TERMINATED_PROFILE_INSPECTION_OUTPUT_UNCONFIRMED. Today a
// write that returns whole after the deadline still exits 0.
func TestTerminatedInspectionCommandOutputBoundaries(t *testing.T) {
	args, raw, selected := terminatedCommandSelection(t)
	for _, kind := range []string{"exact", "short", "vanished", "late-write", "late-visitor", "late-observation"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				value, line := terminatedCommandObservation(selected)
				out := &inspectionWriter{}
				switch kind {
				case "short":
					out.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
				case "vanished":
					out.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
				case "late-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(6 * time.Second); return len(p), nil }
				}
				var diagnostics bytes.Buffer
				started := time.Now()
				var visited error
				code := runTerminatedProfileInspection(args, bytes.NewReader(raw), out, &diagnostics, func(ctx context.Context, _ terminatedProfileInspectionInput, visit func(terminatedProfileInspection) error) error {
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
				})
				want := map[string]struct {
					code        int
					writes      int
					diagnostics string
				}{
					"exact": {0, 1, ""}, "late-write": {0, 1, ""},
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

// The selection decoder applies ipc.CanonicalFields and ipc.ExactByteArrays,
// not ipc.PresentFields. An absent top-level field decodes as its zero value
// and the input rules refuse it (exit 2, INPUT_INVALID, nothing reaches
// native). An absent field the input rules do not judge decodes as zero and
// reaches native: both owner UIDs of the publication's roots, or a
// mutation's whole binding.
func TestTerminatedInspectionCommandAbsentSelectionFields(t *testing.T) {
	args, valid, _ := terminatedCommandSelection(t)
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
			code := runTerminatedProfileInspection(args, strings.NewReader(without(t, c.remove)), &out, &diagnostics, func(context.Context, terminatedProfileInspectionInput, func(terminatedProfileInspection) error) error {
				reached = true
				return errors.New("synthetic refusal")
			})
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
