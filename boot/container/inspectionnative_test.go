//go:build darwin || linux

package container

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

	domainjournal "github.com/legrch/farol/modules/chat/domain/journal"
	chatrepo "github.com/legrch/farol/modules/chat/infra/repos/lifecycle"
	mutationrepo "github.com/legrch/farol/modules/computer/infra/repos/mutation"
	"github.com/legrch/farol/pkg/profile"
	"golang.org/x/sys/unix"
)

var nativeStateInspectionEnabled = flag.Bool("native-state-inspection", false, "run disposable native state inspection composition on the Lead lane")

// Real parser, profile qualification, journal bytes and kernel locks. No app,
// child, network, provider or actual profile; not a packaged executable witness.
func TestNativeStateInspectionCommand(t *testing.T) {
	if !*nativeStateInspectionEnabled {
		t.Skip("requires explicit -native-state-inspection and the native lane")
	}
	parent, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "farol-native-state-inspection-")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("fixture_root=%s retained=true", root)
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
	args := []string{"inspect-native-state", "--profile", "inspection-profile", "--profile-root", root, "--profile-device", strconv.FormatUint(uint64(p.Dev), 10), "--profile-inode", strconv.FormatUint(p.Ino, 10), "--expected-build", BuildID}
	var output, diagnostics bytes.Buffer
	run := func() int {
		output.Reset()
		diagnostics.Reset()
		return Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionBufferCloser{&output}, &diagnostics)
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
	if json.Unmarshal(output.Bytes(), &got) != nil || got.BuildID != BuildID || got.ProfileID != "inspection-profile" || got.BackendGeneration != "original-backend" || got.ChatWriteCount != 0 || got.ChatTurnCount != 0 || got.ChatRetirement || got.ChatIncarnations != 1 || got.RecoveryAuthorized {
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

type inspectionBufferCloser struct{ *bytes.Buffer }

func (inspectionBufferCloser) Close() error { return nil }

// Seam characterization for inspect-native-state over a disposable closed
// profile (real journals and locks; no app, child or provider).
func seamNativeStateFixture(t *testing.T) profile.Binding {
	t.Helper()
	if !*ingressNative {
		t.Skip("Requires exclusive native lane and -ingress-native")
	}
	parent := filepath.Join("..", "..", "_output", "tmp")
	if err := os.MkdirAll(parent, 0700); err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp(parent, "native-state-seam-")
	if err != nil {
		t.Fatal(err)
	}
	if root, err = filepath.Abs(root); err == nil {
		root, err = filepath.EvalSymlinks(root)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.RemoveAll(root); err != nil {
			t.Error(err)
		}
	})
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
	args := []string{"inspect-native-state", "--profile", binding.ProfileID, "--profile-root", binding.Root, "--profile-device", strconv.FormatUint(binding.Device, 10), "--profile-inode", strconv.FormatUint(binding.Inode, 10), "--expected-build", BuildID}
	var output, diagnostics bytes.Buffer
	if code := Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionBufferCloser{&output}, &diagnostics); code != 0 || diagnostics.Len() != 0 {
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
		BuildID, physical(""), physical("chat"), hex.EncodeToString(digest[:]), physical("computer"), physical("computer/mutations"), physical("computer/.mutation-writer.lock"))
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
			args := []string{"inspect-native-state", "--profile", binding.ProfileID, "--profile-root", binding.Root, "--profile-device", strconv.FormatUint(binding.Device, 10), "--profile-inode", strconv.FormatUint(binding.Inode, 10), "--expected-build", BuildID}
			var output, diagnostics bytes.Buffer
			before, beforeErr := preservedDescriptors()
			code := Run(args, io.NopCloser(bytes.NewReader(nil)), inspectionBufferCloser{&output}, &diagnostics)
			after, afterErr := preservedDescriptors()
			if beforeErr != nil || afterErr != nil {
				t.Fatal(beforeErr, afterErr)
			}
			requireSameDescriptors(t, before, after, nil)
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
