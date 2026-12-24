//go:build darwin || linux

package recovery_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"testing"

	"github.com/legrch/farol/apps/engine/boot"
	chatinspection "github.com/legrch/farol/apps/engine/modules/chat/app/services/inspection"
	domainjournal "github.com/legrch/farol/apps/engine/modules/chat/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
	chatrepo "github.com/legrch/farol/apps/engine/modules/chat/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/profile"
	"github.com/legrch/farol/tests/support/role"
	"golang.org/x/sys/unix"
)

var nativeStateInspectionEnabled = flag.Bool("native-state-inspection", false, "run disposable native state inspection composition on the Lead lane")

// inspectNativeState runs the composed native state inspection.
func inspectNativeState(ctx context.Context, binding profile.Binding) (*chatinspection.StateResult, error) {
	return chatInspection().State(ctx, chatinspection.StateQuery{Profile: recovery.RecoveryProfile(binding)})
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

// Real parser, profile qualification, journal bytes and kernel locks. No app,
// child, network, provider or actual profile; not a packaged executable witness.
func TestNativeStateInspectionCommand(t *testing.T) {
	if !*nativeStateInspectionEnabled {
		t.Skip("requires explicit -native-state-inspection and the native lane")
	}
	root := role.Directory(t)
	for _, name := range []string{"computer", "computer/mutations", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	physical := func(name string) unix.Stat_t {
		t.Helper()
		var value unix.Stat_t
		if err := unix.Lstat(name, &value); err != nil {
			t.Fatal(err)
		}
		return value
	}
	p, c, m := physical(root), physical(filepath.Join(root, "chat")), physical(filepath.Join(root, "computer"))
	journal, err := chatrepo.New(context.Background(), chatrepo.Root{Path: filepath.Join(root, "chat"), ProfileID: "inspection-profile", Device: uint64(c.Dev), Inode: c.Ino, OwnerUID: c.Uid}, chatrepo.Limits{Bytes: 1048576, Records: 4096})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := journal.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := journal.OpenFresh(context.Background(), domainjournal.Scope{ProfileID: "inspection-profile", BackendGeneration: "original-backend"}); err != nil {
		t.Fatal(err)
	}
	mutations, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: filepath.Join(root, "computer"), Device: uint64(m.Dev), Inode: m.Ino, OwnerUID: m.Uid})
	if err != nil {
		t.Fatal(err)
	}
	if err := mutations.Close(); err != nil {
		t.Fatal(err)
	}
	args := []string{"inspect-native-state", "--profile", "inspection-profile", "--profile-root", root, "--profile-device", strconv.FormatUint(uint64(p.Dev), 10), "--profile-inode", strconv.FormatUint(p.Ino, 10), "--expected-build", boot.BuildID}
	var output, diagnostics bytes.Buffer
	run := func() int {
		output.Reset()
		diagnostics.Reset()
		return boot.Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&output}, &diagnostics)
	}
	if code := run(); code != 1 || output.Len() != 0 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
		t.Fatal("live Chat owner was inspected", code)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(root, "chat", "chat-lifecycle.json")
	before, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 0 || diagnostics.Len() != 0 {
		t.Fatal("closed component inspection failed", code, diagnostics.String())
	}
	var got nativeStateInspection
	if json.Unmarshal(output.Bytes(), &got) != nil || got.BuildID != boot.BuildID || got.ProfileID != "inspection-profile" || got.BackendGeneration != "original-backend" || got.ChatWriteCount != 0 || got.ChatTurnCount != 0 || got.ChatRetirement || got.ChatIncarnations != 1 || got.RecoveryAuthorized {
		t.Fatal("inspection changed identity or supplied recovery authority", output.String())
	}
	after, err := os.ReadFile(snapshot)
	digest := sha256.Sum256(before)
	if err != nil || !bytes.Equal(before, after) || got.ChatSnapshotSHA256 != hex.EncodeToString(digest[:]) {
		t.Fatal("inspection changed canonical snapshot", err)
	}
	if err := os.WriteFile(filepath.Join(root, "computer", "mutations", ".retained-unknown.tmp"), []byte("unknown staging"), 0600); err != nil {
		t.Fatal(err)
	}
	if code := run(); code != 1 || output.Len() != 0 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
		t.Fatal("nonempty mutation store or staging was omitted", code)
	}
}

// Seam characterization for inspect-native-state over a disposable closed
// profile (real journals and locks; no app, child or provider).
func seamNativeStateFixture(t *testing.T) profile.Binding {
	t.Helper()
	role.Native(t)
	root := role.Directory(t)
	for _, name := range []string{"computer", "computer/mutations", "chat", "task"} {
		if err := os.Mkdir(filepath.Join(root, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	var p, c, m unix.Stat_t
	if unix.Lstat(root, &p) != nil || unix.Lstat(filepath.Join(root, "chat"), &c) != nil || unix.Lstat(filepath.Join(root, "computer"), &m) != nil {
		t.Fatal("fixture identity")
	}
	journal, err := chatrepo.New(context.Background(), chatrepo.Root{Path: filepath.Join(root, "chat"), ProfileID: "inspection-profile", Device: uint64(c.Dev), Inode: c.Ino, OwnerUID: c.Uid}, chatrepo.Limits{Bytes: 1048576, Records: 4096})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := journal.OpenFresh(context.Background(), domainjournal.Scope{ProfileID: "inspection-profile", BackendGeneration: "original-backend"}); err != nil {
		t.Fatal(err)
	}
	if err := journal.Close(); err != nil {
		t.Fatal(err)
	}
	mutations, err := mutationrepo.New(context.Background(), mutationrepo.Root{Path: filepath.Join(root, "computer"), Device: uint64(m.Dev), Inode: m.Ino, OwnerUID: m.Uid})
	if err != nil {
		t.Fatal(err)
	}
	if err := mutations.Close(); err != nil {
		t.Fatal(err)
	}
	return profile.Binding{ProfileID: "inspection-profile", Root: root, Device: uint64(p.Dev), Inode: p.Ino}
}

func TestNativeSeamNativeStateOutputBytes(t *testing.T) {
	binding := seamNativeStateFixture(t)
	args := []string{"inspect-native-state", "--profile", binding.ProfileID, "--profile-root", binding.Root, "--profile-device", strconv.FormatUint(binding.Device, 10), "--profile-inode", strconv.FormatUint(binding.Inode, 10), "--expected-build", boot.BuildID}
	var output, diagnostics bytes.Buffer
	if code := boot.Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&output}, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatal(code, diagnostics.String())
	}
	physical := func(name string) string {
		var s unix.Stat_t
		if err := unix.Lstat(filepath.Join(binding.Root, name), &s); err != nil {
			t.Fatal(err)
		}
		return fmt.Sprintf(`{"device":"%d","inode":"%d"}`, s.Dev, s.Ino)
	}
	snapshot, err := os.ReadFile(filepath.Join(binding.Root, "chat", "chat-lifecycle.json"))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(snapshot)
	expected := fmt.Sprintf(`{"schema":"farol-native-state-inspection/1","inspectionBuildId":%q,"profileId":"inspection-profile","profileRoot":%s,"chatRoot":%s,"observedChatGeneration":"original-backend","chatSnapshotSha256":%q,"chatVersion":3,"chatWriteCount":0,"chatTurnCount":0,"chatIncarnationCount":1,"chatRetirementRecorded":false,"computerRoot":%s,"emptyMutationRoot":%s,"mutationLock":%s,"recoveryAuthorized":false}`+"\n",
		boot.BuildID, physical(""), physical("chat"), hex.EncodeToString(digest[:]), physical("computer"), physical("computer/mutations"), physical("computer/.mutation-writer.lock"))
	if output.String() != expected {
		t.Fatalf("command bytes changed:\n got %q\nwant %q", output.String(), expected)
	}
}

func TestNativeSeamNativeStateRefusals(t *testing.T) {
	cases := map[string]string{
		"missing-root":  "*mutation.Failure(COMPUTER_MUTATION_STORE_UNAVAILABLE)",
		"missing-lock":  "*mutation.Failure(COMPUTER_MUTATION_STORE_UNAVAILABLE)",
		"staged-record": "*mutation.Failure(COMPUTER_MUTATION_STORE_NOT_EMPTY)",
	}
	for _, kind := range []string{"missing-root", "missing-lock", "staged-record"} {
		t.Run(kind, func(t *testing.T) {
			binding := seamNativeStateFixture(t)
			var err error
			switch kind {
			case "missing-root":
				err = os.RemoveAll(filepath.Join(binding.Root, "computer", "mutations"))
			case "missing-lock":
				err = os.Remove(filepath.Join(binding.Root, "computer", ".mutation-writer.lock"))
			case "staged-record":
				err = os.WriteFile(filepath.Join(binding.Root, "computer", "mutations", ".retained-unknown.tmp"), []byte("unknown staging"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			value, err := inspectNativeState(context.Background(), binding)
			if got := seamError(err); got != cases[kind] || value != nil {
				t.Fatalf("refusal changed: %q visits=0", got)
			}
		})
	}
}

// inspect-native-state through Run on the seam fixture: a success writes one
// line with no diagnostic, and a held Chat claim, a staged mutation record or a
// missing mutation lock exits 1 with NATIVE_STATE_INSPECTION_UNAVAILABLE and
// nothing on stdout. Every return leaves the descriptor table as it found it.
func TestNativeSeamNativeStateCommandDescriptors(t *testing.T) {
	for _, kind := range []string{"success", "held-claim", "staged-record", "missing-lock"} {
		t.Run(kind, func(t *testing.T) {
			binding := seamNativeStateFixture(t)
			switch kind {
			case "held-claim":
				var c unix.Stat_t
				if err := unix.Lstat(filepath.Join(binding.Root, "chat"), &c); err != nil {
					t.Fatal(err)
				}
				// A held closed-inspection claim stands in for the live owner here;
				// TestNativeStateInspectionCommand holds the owner itself.
				lease, err := chatrepo.AcquireClosedInspection(context.Background(), chatrepo.Root{Path: filepath.Join(binding.Root, "chat"), ProfileID: binding.ProfileID, Device: uint64(c.Dev), Inode: c.Ino, OwnerUID: c.Uid}, domainjournal.Scope{ProfileID: binding.ProfileID, BackendGeneration: "original-backend"}, chatrepo.Limits{Bytes: 1048576, Records: 4096})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() {
					if err := lease.Close(); err != nil {
						t.Error(err)
					}
				})
			case "staged-record":
				if err := os.WriteFile(filepath.Join(binding.Root, "computer", "mutations", ".retained-unknown.tmp"), []byte("unknown staging"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-lock":
				if err := os.Remove(filepath.Join(binding.Root, "computer", ".mutation-writer.lock")); err != nil {
					t.Fatal(err)
				}
			}
			args := []string{"inspect-native-state", "--profile", binding.ProfileID, "--profile-root", binding.Root, "--profile-device", strconv.FormatUint(binding.Device, 10), "--profile-inode", strconv.FormatUint(binding.Inode, 10), "--expected-build", boot.BuildID}
			var output, diagnostics bytes.Buffer
			before := role.Descriptors()
			code := boot.Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionCommandCloser{&output}, &diagnostics)
			role.SameDescriptors(t, before, role.Descriptors())
			if kind == "success" {
				if code != 0 || diagnostics.Len() != 0 || bytes.Count(output.Bytes(), []byte("\n")) != 1 {
					t.Fatal(code, diagnostics.String(), output.String())
				}
				return
			}
			if code != 1 || output.Len() != 0 || diagnostics.String() != "NATIVE_STATE_INSPECTION_UNAVAILABLE\n" {
				t.Fatalf("exit %d, stdout %q, diagnostics %q", code, output.String(), diagnostics.String())
			}
		})
	}
}
