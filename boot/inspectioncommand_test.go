package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"

	chatport "github.com/legrch/farol/modules/chat/app/port"
	chatinspection "github.com/legrch/farol/modules/chat/app/services/inspection"
	inspectioncommand "github.com/legrch/farol/modules/chat/command/inspection"
	"github.com/legrch/farol/modules/chat/domain/recovery"
	"github.com/legrch/farol/pkg/profile"
)

// The family's operations under their former boot names, for the native and
// seam tests that drive them directly over the composed service.
type (
	terminatedProfileInspectionInput = chatport.TerminatedProfileInput
	terminatedProfileInspection      = chatport.TerminatedProfileInspection
)

// inspectNativeState runs the composed native state inspection.
func inspectNativeState(ctx context.Context, binding profile.Binding) (*chatinspection.StateResult, error) {
	return chatInspection().State(ctx, chatinspection.StateQuery{Profile: recovery.RecoveryProfile(binding)})
}

// inspectTerminatedProfile runs the composed terminated-profile inspection.
func inspectTerminatedProfile(ctx context.Context, in terminatedProfileInspectionInput, visit func(terminatedProfileInspection) error) error {
	_, err := chatInspection().Terminated(ctx, chatinspection.TerminatedQuery{Input: in, Visit: visit})
	return err
}

type inspectionRoot struct {
	Device string `json:"device"`
	Inode  string `json:"inode"`
}

// nativeStateInspection decodes the inspect-native-state line.
type nativeStateInspection struct {
	Schema             string         `json:"schema"`
	BuildID            string         `json:"inspectionBuildId"`
	ProfileID          string         `json:"profileId"`
	ProfileRoot        inspectionRoot `json:"profileRoot"`
	ChatRoot           inspectionRoot `json:"chatRoot"`
	BackendGeneration  string         `json:"observedChatGeneration"`
	ChatSnapshotSHA256 string         `json:"chatSnapshotSha256"`
	ChatVersion        int            `json:"chatVersion"`
	ChatWriteCount     int            `json:"chatWriteCount"`
	ChatTurnCount      int            `json:"chatTurnCount"`
	ChatPlanCount      int            `json:"chatPlanCount,omitempty"`
	ChatIncarnations   int            `json:"chatIncarnationCount"`
	ChatRetirement     bool           `json:"chatRetirementRecorded"`
	ComputerRoot       inspectionRoot `json:"computerRoot"`
	MutationRoot       inspectionRoot `json:"emptyMutationRoot"`
	MutationLock       inspectionRoot `json:"mutationLock"`
	RecoveryAuthorized bool           `json:"recoveryAuthorized"`
}

func inspectionArgs() []string {
	return []string{"--profile", "profile", "--profile-root", "/private/tmp/inspection-only", "--profile-device", "1", "--profile-inode", "9007199254740993", "--expected-build", BuildID}
}

// inspect-terminated-profile through Run refuses missing flags as invalid input.
func TestTerminatedInspectionCommandRunRefusesMissingFlags(t *testing.T) {
	var out, diagnostic bytes.Buffer
	if code := Run([]string{"inspect-terminated-profile"}, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&out}, &diagnostic); code != 2 || out.Len() != 0 || diagnostic.String() != "TERMINATED_PROFILE_INSPECTION_INPUT_INVALID\n" {
		t.Fatal("Run diagnostic dispatch failed", code)
	}
}

// inspect-native-state never touches standard input. A valid binding of a root
// that does not exist reaches qualification and exits 1 with
// NATIVE_STATE_INSPECTION_UNAVAILABLE, nothing on stdout. A missing or
// cancelled context refuses as profile.Invalid before qualification.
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
		value, err := inspectNativeState(ctx, profile.Binding{ProfileID: "profile", Root: root, Device: 1, Inode: 1})
		var failure *profile.Failure
		if value != nil || !errors.As(err, &failure) || failure.Code != profile.Invalid {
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

// record-native-terminal through Run, over the composed record.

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

// unreadConfirmation is a claimed channel no refusal may read.
type unreadConfirmation struct{ t *testing.T }

func (c unreadConfirmation) Read(time.Time, int64) ([]byte, error) {
	c.t.Error("confirmation read")
	return nil, io.ErrUnexpectedEOF
}
func (unreadConfirmation) Close() error { return nil }

func terminalArgs(root string) []string {
	return []string{"--profile", "profile", "--profile-root", root, "--profile-device", "1", "--profile-inode", "9007199254740993", "--receipt-fd=3"}
}

func terminalObservationJSON() string {
	digest := strings.Repeat("ab", 32)
	return `{"handoffId":"handoff","receiptDigest":"` + digest + `","ackDigest":"` + digest + `","backendGeneration":"generation","hostLifetimeId":"host","childLaunchId":"child","exitCode":"0","signal":"","forced":false}`
}

const terminalUsage = "Usage of record-native-terminal:\n  -profile string\n    \texact backend profile ID\n  -profile-device string\n    \tselected root device, canonical decimal\n  -profile-inode string\n    \tselected root inode, canonical decimal\n  -profile-root string\n    \tselected existing physical private profile root\n  -receipt-fd string\n    \tinherited confirmation descriptor, must be 3\n"

// record-native-terminal before any profile effect: flags, among them the
// mandatory --receipt-fd=3, then the claim of its descriptor, then the device
// and inode spellings, refuse with exit 2 before standard input is read; the flag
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
		{"missing-device", append(args[:6:6], "--receipt-fd=3"), valid, 2, false, ""},
		{"missing-receipt-fd", args[:8], valid, 2, false, ""},
		{"wrong-receipt-fd", with(8, "--receipt-fd=4"), valid, 2, false, ""},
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
			var code int
			if r.name == "extra-argument" || r.name == "expected-build" || r.name == "missing-receipt-fd" || r.name == "wrong-receipt-fd" {
				code = Run(append([]string{"record-native-terminal"}, r.args...), terminalInput{streams}, terminalOutput{streams}, &diagnostics)
			} else {
				// A row past the flags claims descriptor 3, which this process
				// does not inherit: the composed command takes a stand-in.
				dependencies := chatInspection()
				dependencies.Confirmation = func() (inspectioncommand.Confirmation, error) { return unreadConfirmation{t}, nil }
				code = inspectioncommand.NewTerminal(dependencies).Run(r.args, terminalInput{streams}, terminalOutput{streams}, &diagnostics)
			}
			if code != r.code || (streams.reads != 0) != r.read || diagnostics.String() != r.diagnostics || streams.writes != 0 || streams.closedIn != 0 || streams.closedOut != 0 {
				t.Fatalf("exit %d, reads %d, writes %d, closed %d/%d, diagnostics %q", code, streams.reads, streams.writes, streams.closedIn, streams.closedOut, diagnostics.String())
			}
		})
	}
}
