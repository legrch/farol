package chat_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/boot"
	"github.com/legrch/farol/apps/engine/boot/container"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainhandoff "github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	recoverycommand "github.com/legrch/farol/apps/engine/modules/chat/inbound/cli/recovery"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/profile"
)

// The family's entry points as the recovery role composes them.
func chatRecovery() recoverycommand.Dependencies { return container.ChatRecovery(boot.BuildID) }

type (
	emptyRecoveryInspectionInput = domainrecovery.EmptyRecoveryInput
	emptyRecoveryProfile         = domainrecovery.RecoveryProfile
	interruptedRetirementInput   = domainrecovery.InterruptedRecovery
	emptyRecoveryInspection      = domainrecovery.EmptyRecoveryInspection
)

// The family's entry points now live in the Chat recovery adapter and service,
// composed exactly as boot registers them. These test-only shims keep the
// existing tests' calls; each adds nothing but the composition.
func runEmptyRecoveryInspection(args []string, in io.Reader, out, diagnostics io.Writer) int {
	return recoverycommand.RunInspect(chatRecovery(), args, in, out, diagnostics)
}

func inspectEmptyRecovery(ctx context.Context, in emptyRecoveryInspectionInput, visit func(emptyRecoveryInspection) error) error {
	_, err := chatRecovery().Inspect(ctx, recovery.InspectCommand{Input: in, Visit: visit})
	return err
}

// The host callback acknowledges the publication it was given; a nil callback
// stays nil.
func prepareEmptyRecovery(ctx context.Context, in emptyRecoveryInspectionInput, hostACK func(domainhandoff.Publication) error) (wire.CoreRetirementAcknowledged, error) {
	cmd := recovery.PrepareCommand{Input: in}
	if hostACK != nil {
		cmd.Host = func(p domainhandoff.Publication) (domainhandoff.Publication, error) { return p, hostACK(p) }
	}
	result, err := chatRecovery().Prepare(ctx, cmd)
	if err != nil {
		return wire.CoreRetirementAcknowledged{}, err
	}
	a := result.Acknowledgement
	return wire.CoreRetirementAcknowledged{HandoffId: a.HandoffID, ReceiptDigest: a.ReceiptDigest, AckDigest: a.AckDigest}, nil
}

type panicEmptyRecoveryIO struct{}

func (panicEmptyRecoveryIO) Read([]byte) (int, error) { panic("input touched before scope admission") }

func (panicEmptyRecoveryIO) Write([]byte) (int, error) {
	panic("output touched before scope admission")
}

func (panicEmptyRecoveryIO) SetReadDeadline(time.Time) error {
	panic("input deadline touched before scope admission")
}

func (panicEmptyRecoveryIO) SetWriteDeadline(time.Time) error {
	panic("output deadline touched before scope admission")
}

func TestEmptyRecoveryCommandInvalidSelectionRefusesBeforeNativeIO(t *testing.T) {
	args := []string{"--profile", "synthetic", "--profile-root", "/private/tmp/never-created-by-this-command", "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
	for _, raw := range []string{"", `{`, `{"unknown":true}`, `{"Profile":{"ProfileID":"other"}}`, `{"OwnerID":"one","OwnerID":"two"}`, `{} {}`, string(bytes.Repeat([]byte(" "), 65537))} {
		var out, diagnostics bytes.Buffer
		if code := runEmptyRecoveryInspection(args, bytes.NewBufferString(raw), &out, &diagnostics); code != 2 || out.Len() != 0 {
			t.Fatal("malformed input reached native observation", code)
		}
	}
	var out, diagnostics bytes.Buffer
	if code := boot.Run([]string{"inspect-empty-recovery"}, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&out}, &diagnostics); code != 2 || out.Len() != 0 {
		t.Fatal(code)
	}
	if err := inspectEmptyRecovery(context.Background(), emptyRecoveryInspectionInput{}, func(emptyRecoveryInspection) error { t.Fatal("invalid source binding reached observer"); return nil }); err == nil {
		t.Fatal("invalid selection accepted")
	}
}

// emptyRecoveryAdmissible is a synthetic selection that passes every admission
// rule of withEmptyRecoveryClaims at a root that does not exist, so the first
// effect it reaches is the profile qualification, which refuses without
// creating anything. Fixture limits: no profile, claim or native state exists.
func emptyRecoveryAdmissible(root string) emptyRecoveryInspectionInput {
	profile := profile.Binding{ProfileID: "p1", Root: root, Device: 1, Inode: 2}
	current := domainhandoff.Binding{ProfileID: "p1", BackendGeneration: "failed-current", BuildID: "old-build", HostLifetimeID: "failed-host", ChildLaunchID: "failed-child", ParentRoot: journal.Root{Device: 1, Inode: 2, OwnerUID: 501}, ChatRoot: journal.Root{Device: 1, Inode: 3, OwnerUID: 501}}
	return emptyRecoveryInspectionInput{Profile: emptyRecoveryProfile(profile), OwnerID: "owner", ComputerID: "computer", AccessDigest: [32]byte{1}, Selection: domainrecovery.EmptyRecoverySelection{OperationID: "835a913b-bc20-42c6-bf56-9b83852cde3c", Current: current, HeadDigest: [32]byte{2}, LifecycleDigest: [32]byte{3}, Next: journal.Scope{ProfileID: "p1", BackendGeneration: "maintenance"}, BuildID: boot.BuildID, HostLifetimeID: "maintenance-host", ChildLaunchID: "maintenance-child"}}
}

const (
	emptyRecoveryAbsentDevRoot       = "/nonexistent/Farol Dev/farol-state/go-core"
	emptyRecoveryAbsentInstalledRoot = "/nonexistent/io.github.legrch.farol/farol-state/go-core"
)

// Every admission rule of the shared claim composition, one row each. A row
// refuses with exactly emptyrecovery.Refused before the profile qualification;
// each control passes admission and is refused by the qualification of its
// absent root instead. Both the inspection and the preparation share the rules.
func TestEmptyRecoveryAdmissionRefusesBeforeQualification(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	dev := func(edit func(*emptyRecoveryInspectionInput)) emptyRecoveryInspectionInput {
		in := emptyRecoveryAdmissible(emptyRecoveryAbsentDevRoot)
		edit(&in)
		return in
	}
	installed := func(edit func(*emptyRecoveryInspectionInput)) emptyRecoveryInspectionInput {
		in := emptyRecoveryAdmissible(emptyRecoveryAbsentInstalledRoot)
		edit(&in)
		return in
	}
	preserved := []domainrecovery.ComputerPreservedRecord{{Key: "result", SHA256: "sha"}}
	refused := []struct {
		name string
		ctx  context.Context
		in   emptyRecoveryInspectionInput
	}{
		{"preserved-and-empty", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledPreserved, in.InstalledEmpty, in.Preserved = true, true, preserved
		})},
		{"preserved-unacknowledged", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledPreserved, in.UnacknowledgedDev, in.Preserved = true, true, preserved
		})},
		{"preserved-interrupted", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledPreserved, in.Interrupted, in.Preserved = true, &interruptedRetirementInput{}, preserved
		})},
		{"preserved-dev-root", nil, dev(func(in *emptyRecoveryInspectionInput) { in.InstalledPreserved, in.Preserved = true, preserved })},
		{"preserved-mutations", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledPreserved, in.Preserved, in.Mutations = true, preserved, make([]domainrecovery.ComputerSettledRecord, 1)
		})},
		{"preserved-no-records", nil, installed(func(in *emptyRecoveryInspectionInput) { in.InstalledPreserved = true })},
		{"cold-restart-not-preserved", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledEmpty, in.ColdRestartBeforeBootSession = true, "boot-session"
		})},
		{"records-not-preserved", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Preserved = preserved })},
		{"empty-unacknowledged", nil, installed(func(in *emptyRecoveryInspectionInput) { in.InstalledEmpty, in.UnacknowledgedDev = true, true })},
		{"empty-interrupted", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledEmpty, in.Interrupted = true, &interruptedRetirementInput{}
		})},
		{"empty-dev-root", nil, dev(func(in *emptyRecoveryInspectionInput) { in.InstalledEmpty = true })},
		{"empty-mutations", nil, installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledEmpty, in.Mutations = true, make([]domainrecovery.ComputerSettledRecord, 1)
		})},
		{"unacknowledged-interrupted", nil, dev(func(in *emptyRecoveryInspectionInput) {
			in.UnacknowledgedDev, in.Interrupted = true, &interruptedRetirementInput{}
		})},
		{"unacknowledged-installed-root", nil, installed(func(in *emptyRecoveryInspectionInput) { in.UnacknowledgedDev = true })},
		{"cancelled", cancelled, dev(func(*emptyRecoveryInspectionInput) {})},
		{"profile-binding", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Profile.Device = 0 })},
		{"owner-id", nil, dev(func(in *emptyRecoveryInspectionInput) { in.OwnerID = "" })},
		{"computer-id", nil, dev(func(in *emptyRecoveryInspectionInput) { in.ComputerID = "bad id" })},
		{"build", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Selection.BuildID = boot.BuildID + "-other" })},
		{"profile-id", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Selection.Current.ProfileID = "p2" })},
		{"parent-device", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Selection.Current.ParentRoot.Device = 9 })},
		{"parent-inode", nil, dev(func(in *emptyRecoveryInspectionInput) { in.Selection.Current.ParentRoot.Inode = 9 })},
	}
	for _, row := range refused {
		t.Run(row.name, func(t *testing.T) {
			ctx := row.ctx
			if ctx == nil {
				ctx = context.Background()
			}
			err := inspectEmptyRecovery(ctx, row.in, func(emptyRecoveryInspection) error { t.Fatal("refused selection reached the visitor"); return nil })
			if err != domainrecovery.EmptyRefused {
				t.Fatalf("inspection = %v, want exactly %v", err, domainrecovery.EmptyRefused)
			}
			ack, err := prepareEmptyRecovery(ctx, row.in, func(domainhandoff.Publication) error { t.Fatal("refused selection reached the host"); return nil })
			if !errors.Is(err, domainrecovery.EmptyRefused) || errors.Is(err, handoff.Unknown) || ack != (wire.CoreRetirementAcknowledged{}) {
				t.Fatalf("preparation = %v, %v; want emptyrecovery.Refused without UNKNOWN", ack, err)
			}
		})
	}
	admitted := []struct {
		name string
		in   emptyRecoveryInspectionInput
	}{
		{"settled", dev(func(*emptyRecoveryInspectionInput) {})},
		{"interrupted", dev(func(in *emptyRecoveryInspectionInput) { in.Interrupted = &interruptedRetirementInput{} })},
		{"unacknowledged", dev(func(in *emptyRecoveryInspectionInput) { in.UnacknowledgedDev = true })},
		{"installed-empty", installed(func(in *emptyRecoveryInspectionInput) { in.InstalledEmpty = true })},
		{"installed-preserved", installed(func(in *emptyRecoveryInspectionInput) { in.InstalledPreserved, in.Preserved = true, preserved })},
		{"cold-restart", installed(func(in *emptyRecoveryInspectionInput) {
			in.InstalledPreserved, in.Preserved, in.ColdRestartBeforeBootSession = true, preserved, "boot-session"
		})},
	}
	for _, row := range admitted {
		t.Run("admitted-"+row.name, func(t *testing.T) {
			err := inspectEmptyRecovery(context.Background(), row.in, func(emptyRecoveryInspection) error { t.Fatal("absent root reached the visitor"); return nil })
			var failure *profile.Failure
			if err == nil || errors.Is(err, domainrecovery.EmptyRefused) || !errors.As(err, &failure) {
				t.Fatalf("inspection = %v, want the profile qualification refusal", err)
			}
			_, err = prepareEmptyRecovery(context.Background(), row.in, func(domainhandoff.Publication) error { t.Fatal("absent root reached the host"); return nil })
			if err == nil || errors.Is(err, domainrecovery.EmptyRefused) || errors.Is(err, handoff.Unknown) || !errors.As(err, &failure) {
				t.Fatalf("preparation = %v, want the profile qualification refusal without UNKNOWN", err)
			}
		})
	}
	if err := inspectEmptyRecovery(context.Background(), dev(func(*emptyRecoveryInspectionInput) {}), nil); err != domainrecovery.EmptyRefused {
		t.Fatalf("nil visitor = %v", err)
	}
	if _, err := prepareEmptyRecovery(context.Background(), dev(func(*emptyRecoveryInspectionInput) {}), nil); err != handoff.Invalid {
		t.Fatalf("nil host = %v", err)
	}
}

// inspect-empty-recovery: a binding refusal names the input and leaves stdin
// unread; a frame refusal is silent; a refusal after decoding (admission or the
// absent root) names the inspection. Stdout is never written and the caller's
// streams are never closed.
func TestEmptyRecoveryInspectionCommandRefusalBytes(t *testing.T) {
	binding := func(edit func([]string) []string) []string {
		return edit([]string{"--profile", "p1", "--profile-root", emptyRecoveryAbsentDevRoot, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID})
	}
	same := func(args []string) []string { return args }
	for name, args := range map[string][]string{
		"wrong-build":    binding(func(a []string) []string { a[9] = boot.BuildID + "-other"; return a }),
		"device-zero":    binding(func(a []string) []string { a[5] = "0"; return a }),
		"device-padded":  binding(func(a []string) []string { a[5] = "01"; return a }),
		"inode-sign":     binding(func(a []string) []string { a[7] = "+2"; return a }),
		"relative-root":  binding(func(a []string) []string { a[3] = "go-core"; return a }),
		"duplicate-flag": binding(func(a []string) []string { a[8] = "--profile"; return a }),
		"unknown-flag":   binding(func(a []string) []string { a[8] = "--build"; return a }),
		"empty-value":    binding(func(a []string) []string { a[1] = ""; return a }),
		"short":          binding(func(a []string) []string { return a[:8] }),
		"long":           binding(func(a []string) []string { return append(a, "--x", "y") }),
	} {
		t.Run(name, func(t *testing.T) {
			var diagnostics bytes.Buffer
			if code := runEmptyRecoveryInspection(args, panicEmptyRecoveryIO{}, panicEmptyRecoveryIO{}, &diagnostics); code != 2 || diagnostics.String() != "EMPTY_RECOVERY_INSPECTION_INPUT_INVALID\n" {
				t.Fatalf("= %d, %q", code, diagnostics.String())
			}
		})
	}
	valid, err := json.Marshal(func() emptyRecoveryInspectionInput {
		in := emptyRecoveryAdmissible(emptyRecoveryAbsentDevRoot)
		in.Profile = emptyRecoveryProfile{}
		return in
	}())
	if err != nil {
		t.Fatal(err)
	}
	unadmitted := bytes.Replace(valid, []byte(`"OwnerID":"owner"`), []byte(`"OwnerID":""`), 1)
	for _, c := range []struct {
		name, frame string
		code        int
		diagnostics string
	}{
		{"empty", "", 2, ""},
		{"malformed", "{", 2, ""},
		{"unknown-field", `{"unknown":true}`, 2, ""},
		{"alias", `{"ownerid":"owner"}`, 2, ""},
		{"duplicate", `{"OwnerID":"a","OwnerID":"b"}`, 2, ""},
		{"trailing", "{} {}", 2, ""},
		{"selected-profile", `{"Profile":{"ProfileID":"p1"}}`, 2, ""},
		{"oversize", string(bytes.Repeat([]byte(" "), 65537)), 2, ""},
		{"unadmitted", string(unadmitted), 1, "EMPTY_RECOVERY_INSPECTION_REFUSED\n"},
		{"absent-root", string(valid), 1, "EMPTY_RECOVERY_INSPECTION_REFUSED\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			out := &emptyRecoveryClosingOutput{}
			in := &emptyRecoveryClosingInput{Reader: bytes.NewReader([]byte(c.frame))}
			var diagnostics bytes.Buffer
			code := boot.Run(append([]string{"inspect-empty-recovery"}, binding(same)...), in, out, &diagnostics)
			if code != c.code || out.Len() != 0 || diagnostics.String() != c.diagnostics || in.closes != 0 || out.closes != 0 {
				t.Fatalf("= %d, stdout %q, diagnostics %q, closes %d/%d", code, out.String(), diagnostics.String(), in.closes, out.closes)
			}
		})
	}
}

type emptyRecoveryClosingInput struct {
	io.Reader
	closes int
}

func (s *emptyRecoveryClosingInput) Close() error { s.closes++; return nil }

type emptyRecoveryClosingOutput struct {
	bytes.Buffer
	closes int
}

func (s *emptyRecoveryClosingOutput) Close() error { s.closes++; return nil }

func (*emptyRecoveryClosingInput) SetReadDeadline(time.Time) error { return nil }

func (*emptyRecoveryClosingOutput) SetWriteDeadline(time.Time) error { return nil }

// Each recovery command is registered over the role that holds its operation:
// a complete selection of an absent profile reaches the operation, which
// refuses it. Over the other role the operation would be missing.
func TestRecoveryCommandsReachTheirOwnRole(t *testing.T) {
	frame := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw) + "\n"
	}
	dev := emptyRecoveryAdmissible(emptyRecoveryAbsentDevRoot)
	dev.Profile = emptyRecoveryProfile{}
	installed := dev
	installed.InstalledEmpty = true
	preserved := preservedOwnerBindingFrame(t, 1, true)
	for _, c := range []struct{ command, root, frame, diagnostics string }{
		{"inspect-empty-recovery", emptyRecoveryAbsentDevRoot, frame(dev), "EMPTY_RECOVERY_INSPECTION_REFUSED\n"},
		{"prepare-empty-recovery", emptyRecoveryAbsentDevRoot, frame(dev), "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
		{"prepare-installed-empty-recovery", "/nonexistent/io.github.legrch.farol/farol-state/go-core", frame(installed), "EMPTY_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
		{"inspect-prepared-empty-recovery", emptyRecoveryAbsentDevRoot, frame(domainrecovery.PreparedEmptyInput{Original: dev}), "PREPARED_EMPTY_INSPECTION_REFUSED\n"},
		{"observe-preserved-profile", emptyRecoveryAbsentDevRoot, preserved, "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"},
		{"discover-preserved-profile", emptyRecoveryAbsentDevRoot, preserved, "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"},
		{"prepare-preserved-recovery", emptyRecoveryAbsentDevRoot, preserved, "PRESERVED_RECOVERY_PREPARATION_REFUSED_OR_UNKNOWN\n"},
	} {
		t.Run(c.command, func(t *testing.T) {
			if c.command == "inspect-prepared-empty-recovery" && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
				t.Skip("a prepared recovery is inspected only on Darwin and Linux")
			}
			in, out := &emptyRecoveryClosingInput{Reader: strings.NewReader(c.frame)}, &emptyRecoveryClosingOutput{}
			var diagnostics bytes.Buffer
			args := []string{c.command, "--profile", "p1", "--profile-root", c.root, "--profile-device", "1", "--profile-inode", "2", "--expected-build", boot.BuildID}
			if code := boot.Run(args, in, out, &diagnostics); code != 1 || out.Len() != 0 || diagnostics.String() != c.diagnostics {
				t.Fatalf("= %d, stdout %q, diagnostics %q", code, out.String(), diagnostics.String())
			}
		})
	}
}
