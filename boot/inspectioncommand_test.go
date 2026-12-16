package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func inspectionArgs() []string {
	return []string{"--profile", "profile", "--profile-root", "/private/tmp/inspection-only", "--profile-device", "1", "--profile-inode", "9007199254740993", "--expected-build", BuildID}
}

func TestInspectionCommandRejectsCrossedInputBeforeSelection(t *testing.T) {
	for _, kind := range []string{"missing", "duplicate", "unknown", "build", "device", "inode", "zero", "root", "profile", "overflow"} {
		t.Run(kind, func(t *testing.T) {
			args := inspectionArgs()
			switch kind {
			case "missing":
				args = args[:len(args)-1]
			case "duplicate":
				args[8], args[9] = "--profile", "other"
			case "unknown":
				args[0] = "--home"
			case "build":
				args[9] += "-other"
			case "device":
				args[5] = "01"
			case "inode":
				args[7] = "+1"
			case "zero":
				args[7] = "0"
			case "root":
				args[3] = "/private/tmp/a/../b"
			case "profile":
				args[1] = ""
			case "overflow":
				args[7] = "18446744073709551616"
			}
			calls := 0
			var out, diagnostic bytes.Buffer
			code := runNativeStateInspection(args, &out, &diagnostic, func(context.Context, ProfileBinding) (*nativeStateInspection, error) {
				calls++
				return nil, nil
			})
			if code != 2 || calls != 0 || out.Len() != 0 || diagnostic.String() != "NATIVE_STATE_INSPECTION_INPUT_INVALID\n" {
				t.Fatal("invalid input reached selection or exposed details", code, calls)
			}
		})
	}
}

func TestInspectionCommandRetainsExactMetadataWithoutRecoveryAuthority(t *testing.T) {
	var out, diagnostic bytes.Buffer
	calls := 0
	code := runNativeStateInspection(inspectionArgs(), &out, &diagnostic, func(ctx context.Context, b ProfileBinding) (*nativeStateInspection, error) {
		calls++
		if _, ok := ctx.Deadline(); !ok || b.ProfileID != "profile" || b.Device != 1 || b.Inode != 9007199254740993 {
			t.Fatal("crossed binding or missing deadline", b)
		}
		return &nativeStateInspection{Schema: "farol-native-state-inspection/1", BuildID: BuildID, ProfileID: b.ProfileID, ProfileRoot: inspectionPhysical(b.Device, b.Inode)}, nil
	})
	var value map[string]any
	if code != 0 || calls != 1 || diagnostic.Len() != 0 || json.Unmarshal(out.Bytes(), &value) != nil || value["recoveryAuthorized"] != false || value["profileRoot"].(map[string]any)["inode"] != "9007199254740993" {
		t.Fatal("metadata lost identity/precision or invented authority", out.String())
	}
}

type inspectionShortWriter struct{}

func (inspectionShortWriter) Write(p []byte) (int, error) { return len(p) - 1, nil }

func TestInspectionCommandFailureDisclosesNoRawErrorAndNeverRepeats(t *testing.T) {
	for _, kind := range []string{"error", "missing", "short-write"} {
		t.Run(kind, func(t *testing.T) {
			var out, diagnostic bytes.Buffer
			var writer io.Writer = &out
			if kind == "short-write" {
				writer = inspectionShortWriter{}
			}
			calls := 0
			code := runNativeStateInspection(inspectionArgs(), writer, &diagnostic, func(context.Context, ProfileBinding) (*nativeStateInspection, error) {
				calls++
				if kind == "error" {
					return nil, errors.New("private raw diagnostic must not be disclosed")
				}
				if kind == "missing" {
					return nil, nil
				}
				return &nativeStateInspection{}, nil
			})
			if code != 1 || calls != 1 || out.Len() != 0 || strings.Contains(diagnostic.String(), "private") {
				t.Fatal("failed inspection repeated or disclosed raw data", code, calls)
			}
		})
	}
}

// inspectionWriter records every Write call of a command's one output line and
// answers it as its observer would: exactly, short, vanished or after a delay.
type inspectionWriter struct {
	writes [][]byte
	answer func(p []byte) (int, error)
}

func (w *inspectionWriter) Write(p []byte) (int, error) {
	w.writes = append(w.writes, append([]byte(nil), p...))
	if w.answer == nil {
		return len(p), nil
	}
	return w.answer(p)
}

// inspectionStateLine is a fully populated observation and its exact line.
func inspectionStateLine(planCount int) (*nativeStateInspection, string) {
	value := &nativeStateInspection{Schema: "farol-native-state-inspection/1", BuildID: BuildID, ProfileID: "profile", ProfileRoot: inspectionPhysical(1, 9007199254740993), ChatRoot: inspectionPhysical(2, 3),
		BackendGeneration: "generation", ChatSnapshotSHA256: "ab", ChatVersion: 3, ChatWriteCount: 4, ChatTurnCount: 5, ChatPlanCount: planCount, ChatIncarnations: 6, ChatRetirement: true,
		ComputerRoot: inspectionPhysical(7, 8), MutationRoot: inspectionPhysical(9, 10), MutationLock: inspectionPhysical(11, 12)}
	plan := ""
	if planCount != 0 {
		plan = `"chatPlanCount":` + strconv.Itoa(planCount) + `,`
	}
	return value, `{"schema":"farol-native-state-inspection/1","inspectionBuildId":` + strconv.Quote(BuildID) + `,"profileId":"profile","profileRoot":{"device":"1","inode":"9007199254740993"},"chatRoot":{"device":"2","inode":"3"},"observedChatGeneration":"generation","chatSnapshotSha256":"ab","chatVersion":3,"chatWriteCount":4,"chatTurnCount":5,` + plan + `"chatIncarnationCount":6,"chatRetirementRecorded":true,"computerRoot":{"device":"7","inode":"8"},"emptyMutationRoot":{"device":"9","inode":"10"},"mutationLock":{"device":"11","inode":"12"},"recoveryAuthorized":false}` + "\n"
}

// inspect-native-state: the deadline is exactly 2 s from the call; the line is
// written once, whole, after the observation returned inside the deadline. A
// refused, missing or late observation exits 1 with
// NATIVE_STATE_INSPECTION_UNAVAILABLE and writes nothing; a short or failed
// write exits 1 with NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED. Today a write
// that returns whole after the deadline still exits 0: nothing rechecks the
// deadline after the observation.
func TestInspectionCommandOutputBoundaries(t *testing.T) {
	for _, kind := range []string{"exact", "exact-plan", "short", "vanished", "late-write", "late-observation", "refused", "missing"} {
		t.Run(kind, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				plan := 0
				if kind == "exact-plan" {
					plan = 7
				}
				value, line := inspectionStateLine(plan)
				out := &inspectionWriter{}
				switch kind {
				case "short":
					out.answer = func(p []byte) (int, error) { return len(p) - 1, nil }
				case "vanished":
					out.answer = func([]byte) (int, error) { return 0, io.ErrClosedPipe }
				case "late-write":
					out.answer = func(p []byte) (int, error) { time.Sleep(3 * time.Second); return len(p), nil }
				}
				var diagnostics bytes.Buffer
				started := time.Now()
				calls := 0
				code := runNativeStateInspection(inspectionArgs(), out, &diagnostics, func(ctx context.Context, b ProfileBinding) (*nativeStateInspection, error) {
					calls++
					if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(started.Add(2*time.Second)) {
						t.Errorf("deadline %v, want %v", deadline, started.Add(2*time.Second))
					}
					switch kind {
					case "late-observation":
						time.Sleep(2*time.Second + time.Millisecond)
					case "refused":
						return nil, errors.New("refused")
					case "missing":
						return nil, nil
					}
					return value, nil
				})
				want := map[string]struct {
					code        int
					writes      int
					diagnostics string
				}{
					"exact": {0, 1, ""}, "exact-plan": {0, 1, ""}, "late-write": {0, 1, ""},
					"short":            {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"vanished":         {1, 1, "NATIVE_STATE_INSPECTION_OUTPUT_UNCONFIRMED\n"},
					"late-observation": {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
					"refused":          {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
					"missing":          {1, 0, "NATIVE_STATE_INSPECTION_UNAVAILABLE\n"},
				}[kind]
				if code != want.code || calls != 1 || len(out.writes) != want.writes || diagnostics.String() != want.diagnostics {
					t.Fatalf("exit %d, calls %d, writes %d, diagnostics %q", code, calls, len(out.writes), diagnostics.String())
				}
				if want.writes == 1 && string(out.writes[0]) != line {
					t.Fatalf("line changed:\n got %q\nwant %q", out.writes[0], line)
				}
			})
		})
	}
}

// inspect-native-state never touches standard input. A valid binding of a root
// that does not exist reaches qualification and exits 1 with
// NATIVE_STATE_INSPECTION_UNAVAILABLE, nothing on stdout. A missing or
// cancelled context refuses as ProfileInvalid before qualification.
func TestInspectionCommandRunLeavesStdinAndRefusesAnAbsentProfile(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	args := append([]string{"inspect-native-state"}, inspectionArgs()...)
	args[4] = root
	var out, diagnostics bytes.Buffer
	if code := Run(args, inspectionUntouchedInput{t}, inspectionCommandCloser{&out}, &diagnostics); code != 1 || out.Len() != 0 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
		t.Fatalf("exit %d, stdout %q, diagnostics %q", code, out.String(), diagnostics.String())
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for _, ctx := range []context.Context{nil, cancelled} {
		value, err := inspectNativeState(ctx, ProfileBinding{ProfileID: "profile", Root: root, Device: 1, Inode: 1})
		var failure *ProfileFailure
		if value != nil || !errors.As(err, &failure) || failure.Code != ProfileInvalid {
			t.Fatalf("context refusal changed: %v %v", value, err)
		}
	}
}

// inspectionUntouchedInput fails the test if the command uses standard input.
type inspectionUntouchedInput struct{ t *testing.T }

func (i inspectionUntouchedInput) Read([]byte) (int, error) {
	i.t.Error("standard input read")
	return 0, io.EOF
}

func (i inspectionUntouchedInput) Close() error {
	i.t.Error("standard input closed")
	return nil
}

// record-native-terminal shares this family's test file until it moves.

// terminalStreams records what the terminal recorder does with its streams.
type terminalStreams struct {
	in                io.Reader
	reads, closedIn   int
	out               bytes.Buffer
	writes, closedOut int
}

func (s *terminalStreams) Read(p []byte) (int, error) {
	s.reads++
	if s.in == nil {
		return 0, io.EOF
	}
	return s.in.Read(p)
}

type terminalInput struct{ *terminalStreams }

func (i terminalInput) Close() error { i.closedIn++; return nil }

type terminalOutput struct{ *terminalStreams }

func (o terminalOutput) Write(p []byte) (int, error) { o.writes++; return o.out.Write(p) }
func (o terminalOutput) Close() error                { o.closedOut++; return nil }

func terminalArgs(root string) []string {
	return []string{"--profile", "profile", "--profile-root", root, "--profile-device", "1", "--profile-inode", "9007199254740993"}
}

func terminalObservationJSON() string {
	digest := strings.Repeat("ab", 32)
	return `{"handoffId":"handoff","receiptDigest":"` + digest + `","ackDigest":"` + digest + `","backendGeneration":"generation","hostLifetimeId":"host","childLaunchId":"child","exitCode":"0","signal":"","forced":false}`
}

const terminalUsage = "Usage of record-native-terminal:\n  -profile string\n    \texact backend profile ID\n  -profile-device string\n    \tselected root device, canonical decimal\n  -profile-inode string\n    \tselected root inode, canonical decimal\n  -profile-root string\n    \tselected existing physical private profile root\n"

// record-native-terminal before any profile effect: flags, then the device and
// inode spellings, refuse with exit 2 before standard input is read; the flag
// package's own refusals print its usage, every other refusal is silent. The
// flag package's spellings are accepted as they are: a single dash, "=" and a
// repeated flag. Standard input is read to at most 8192 bytes and must be one
// valid CoreTerminalObservation; anything else exits 2 silently. An accepted
// observation reaches profile qualification, which refuses an absent root with
// exit 1 and the one diagnostic line. Neither stream is closed and stdout is
// never written on these paths.
func TestTerminalCommandRefusesBeforeProfileEffects(t *testing.T) {
	root := filepath.Join(t.TempDir(), "absent")
	valid := terminalObservationJSON()
	refused := "farol terminal record: refused or unknown\n"
	type row struct {
		name        string
		args        []string
		stdin       string
		code        int
		read        bool
		diagnostics string
	}
	args := terminalArgs(root)
	with := func(i int, value string) []string {
		a := append([]string(nil), args...)
		a[i] = value
		return a
	}
	rows := []row{
		{"accepted", args, valid, 1, true, refused},
		{"extra-argument", append(append([]string(nil), args...), "extra"), valid, 2, false, ""},
		{"expected-build", append(append([]string(nil), args...), "--expected-build", BuildID), valid, 2, false, "flag provided but not defined: -expected-build\n" + terminalUsage},
		{"missing-device", args[:6], valid, 2, false, ""},
		{"empty-profile", with(1, ""), valid, 1, true, refused},
		{"single-dash", with(0, "-profile"), valid, 1, true, refused},
		{"repeated", append(append([]string(nil), args...), "--profile", "other"), valid, 1, true, refused},
	}
	for _, v := range []string{"", "0", "01", "+1", "-1", "18446744073709551616", " 1"} {
		rows = append(rows, row{"device=" + v, with(5, v), valid, 2, false, ""}, row{"inode=" + v, with(7, v), valid, 2, false, ""})
	}
	padded := valid + strings.Repeat(" ", 8192-len(valid))
	rows = append(rows,
		row{"stdin-8192", args, padded, 1, true, refused},
		row{"stdin-8193", args, padded + " ", 2, true, ""},
		// The schema bounds exitCode to 11 bytes of an optional sign and digits;
		// its int32 range and canonical spelling are judged after qualification.
		row{"exit-11-bytes", args, strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"-2147483649"`, 1), 1, true, refused},
		row{"exit-leading-zero", args, strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"01"`, 1), 1, true, refused},
	)
	for name, stdin := range map[string]string{
		"empty": "", "truncated": "{", "null": "null", "array": "[]",
		"duplicate":  strings.Replace(valid, `"forced":false`, `"forced":false,"forced":true`, 1),
		"unknown":    strings.Replace(valid, `"forced":false`, `"forced":false,"other":1`, 1),
		"second":     valid + valid,
		"exit-text":  strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"x"`, 1),
		"exit-long":  strings.Replace(valid, `"exitCode":"0"`, `"exitCode":"-21474836480"`, 1),
		"signal":     strings.Replace(valid, `"signal":""`, `"signal":"TERM"`, 1),
		"handoff-id": strings.Replace(valid, `"handoffId":"handoff"`, `"handoffId":""`, 1),
		"forced":     strings.Replace(valid, `"forced":false`, `"forced":"false"`, 1),
		"case":       strings.Replace(valid, `"forced"`, `"Forced"`, 1),
	} {
		rows = append(rows, row{"stdin-" + name, args, stdin, 2, true, ""})
	}
	for _, field := range []string{"handoffId", "receiptDigest", "ackDigest", "backendGeneration", "hostLifetimeId", "childLaunchId", "exitCode", "signal", "forced"} {
		var object map[string]any
		if err := json.Unmarshal([]byte(valid), &object); err != nil {
			t.Fatal(err)
		}
		delete(object, field)
		raw, err := json.Marshal(object)
		if err != nil {
			t.Fatal(err)
		}
		rows = append(rows, row{"absent-" + field, args, string(raw), 2, true, ""})
	}
	for _, r := range rows {
		t.Run(r.name, func(t *testing.T) {
			streams := &terminalStreams{in: strings.NewReader(r.stdin)}
			var diagnostics bytes.Buffer
			code := Run(append([]string{"record-native-terminal"}, r.args...), terminalInput{streams}, terminalOutput{streams}, &diagnostics)
			if code != r.code || (streams.reads != 0) != r.read || diagnostics.String() != r.diagnostics || streams.writes != 0 || streams.closedIn != 0 || streams.closedOut != 0 {
				t.Fatalf("exit %d, reads %d, writes %d, closed %d/%d, diagnostics %q", code, streams.reads, streams.writes, streams.closedIn, streams.closedOut, diagnostics.String())
			}
		})
	}
}
