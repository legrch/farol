//go:build darwin || linux

package delivery

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/infra/repos/codec"
)

const id = "0123456789abcdef0123456789abcdef"

var (
	digest = strings.Repeat("a", 64)
	began  = delivery.Intent{BuildID: digest, ArchiveSHA256: digest, Folder: &delivery.Folder{
		Step: delivery.Downloading, ID: id, Producer: delivery.Producer{PID: 42, Start: "Fri Nov 20 10:00:00 2026"},
	}}
)

// updateRoot is a private folder of a disposable profile.
func updateRoot(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "installed-updates")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	return root
}

func content(t *testing.T, root, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(root, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func names(t *testing.T, root string) string {
	t.Helper()
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var all []string
	for _, entry := range entries {
		all = append(all, entry.Name())
	}
	return strings.Join(all, " ")
}

func TestARecordIsReplacedWholeOrNotAtAll(t *testing.T) {
	full := unix.ENOSPC
	for name, fail := range map[string]func(*Repo){
		"create": func(r *Repo) { r.system.create = func(int, string) (*os.File, error) { return nil, full } },
		"sync":   func(r *Repo) { r.system.sync = func(*os.File) error { return full } },
		"rename": func(r *Repo) { r.system.rename = func(int, string, int, string) error { return full } },
	} {
		t.Run(name, func(t *testing.T) {
			root, r := updateRoot(t), New()
			if err := r.write(root, "a.json", []byte("old")); err != nil {
				t.Fatal(err)
			}
			fail(r)
			if err := r.write(root, "a.json", []byte("new")); !r.NoRoom(err) {
				t.Errorf("error = %v", err)
			}
			if got := content(t, root, "a.json"); got != "old" || names(t, root) != "a.json" {
				t.Errorf("record %q among %s", got, names(t, root))
			}
		})
	}
}

func TestARecordIsPrivateAndOfABoundedSize(t *testing.T) {
	root, r := updateRoot(t), New()
	if err := r.write(root, "a.json", make([]byte, codec.MaxRecordBytes+1)); err == nil || names(t, root) != "" {
		t.Errorf("a record that no reader takes was written: %v", err)
	}
	if err := r.write(root, "a.json", []byte("{}")); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Lstat(filepath.Join(root, "a.json")); err != nil || info.Mode() != 0o600 {
		t.Error(info, err)
	}
	if err := os.Chmod(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if r.write(root, "a.json", []byte("[]")) == nil || r.absent(root, "none") {
		t.Error("a folder that others can enter is used")
	}
}

func TestOnlyOnesOwnRecordIsRead(t *testing.T) {
	for name, prepare := range map[string]func(path string) error{
		"a link": func(path string) error { return os.Symlink("other", path) },
		"two names": func(path string) error {
			return errors.Join(os.WriteFile(path, []byte("{}"), 0o600), os.Link(path, path+"2"))
		},
		"open to others": func(path string) error { return errors.Join(os.WriteFile(path, nil, 0o600), os.Chmod(path, 0o644)) },
		"too large":      func(path string) error { return os.WriteFile(path, make([]byte, codec.MaxRecordBytes+1), 0o600) },
		"a folder":       func(path string) error { return os.Mkdir(path, 0o700) },
		"a pipe":         func(path string) error { return unix.Mkfifo(path, 0o600) },
	} {
		root, r := updateRoot(t), New()
		if err := prepare(filepath.Join(root, "a.json")); err != nil {
			t.Fatal(err)
		}
		if data, _, err := r.read(root, "a.json"); err == nil {
			t.Errorf("%s was read: %q", name, data)
		}
		if r.absent(root, "a.json") {
			t.Errorf("%s is absent", name)
		}
	}
	if data, _, err := New().read(updateRoot(t), "a.json"); data != nil || err != nil {
		t.Errorf("no record: %q, %v", data, err)
	}
}

func TestIDsAreNewNames(t *testing.T) {
	one, two := New().ID(), New().ID()
	if len(one) != 32 || strings.Trim(one, "0123456789abcdef") != "" || one == two {
		t.Error(one, two)
	}
}

func TestWitnessRetirementNeverUnlinksProtocolNames(t *testing.T) {
	for _, name := range []string{exchangeFile, retiringInterrupted} {
		for _, when := range []string{"before move", "at unlink", "failure", "success"} {
			t.Run(name+"/"+when, func(t *testing.T) {
				root, r := updateRoot(t), New()
				parent, err := os.Open(root)
				if err != nil {
					t.Fatal(err)
				}
				defer parent.Close()
				write := func(data string) {
					if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
						t.Fatal(err)
					}
				}
				write("original")
				move, unlink := r.system.exclusive, r.system.unlink
				r.system.exclusive = func(fd int, from, to string) error {
					if from == name && when == "before move" {
						write("foreign")
					}
					return move(fd, from, to)
				}
				r.system.unlink = func(fd int, path string, flags int) error {
					if path == name {
						t.Fatal("unlinked protocol name")
					}
					if when == "at unlink" {
						write("foreign")
					}
					if when == "failure" {
						return errChanged
					}
					return unlink(fd, path, flags)
				}
				err = r.retireWitness(parent, name, digestOf([]byte("original")), func() bool { return true })
				if when == "success" {
					if err != nil || !r.absent(root, name) {
						t.Fatal(err)
					}
					return
				}
				want := "foreign"
				if when == "failure" {
					want = "original"
				}
				if err == nil || content(t, root, name) != want {
					t.Fatal("lost witness")
				}
				if owner, e := New().Claim(root); e == nil {
					owner.Release()
					t.Fatal("unfenced conflict")
				}
			})
		}
	}
}

func TestInterruptedWitnessMoveFencesFreshStart(t *testing.T) {
	root := updateRoot(t)
	r := New()
	name := retirementPrefix + r.ID()
	if err := os.WriteFile(filepath.Join(root, name), []byte("evidence"), 0600); err != nil {
		t.Fatal(err)
	}
	fresh := settleMachine{folder: settleFolder{root: root}, runs: "source"}
	if got, _ := fresh.start(t, r); got != "UPDATE_RECOVERY_UNAVAILABLE" || content(t, root, name) != "evidence" {
		t.Fatal(got)
	}
}

// Only the witness retirement runs in the child. The surrounding records are
// synthetic bytes: startup must stop at the claim before interpreting them.
func TestProcessExitBeforeWitnessUnlinkFencesRecovery(t *testing.T) {
	const child = "FAROL_TEST_EXIT_BEFORE_WITNESS_UNLINK"
	const interrupted = 73
	const prior = "displaced offer"
	if os.Getenv(child) == "1" {
		parent, err := os.Open(".")
		if err != nil {
			t.Fatal(err)
		}
		defer parent.Close()
		r := New()
		r.system.unlink = func(fd int, name string, flags int) error {
			if fd != int(parent.Fd()) || !strings.HasPrefix(name, retirementPrefix) || flags != 0 {
				t.Fatalf("unexpected unlink of %q", name)
			}
			os.Exit(interrupted)
			return nil
		}
		err = r.retireWitness(parent, exchangeFile, digestOf([]byte(prior)), func() bool { return true })
		t.Fatalf("retirement returned before interruption: %v", err)
	}

	root := updateRoot(t)
	const ready, pending = "approved offer", "pending import"
	for name, data := range map[string]string{exchangeFile: prior, readyFile: ready, intentFile: pending} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), child+"=1")
	output, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != interrupted {
		t.Fatalf("child did not reach private unlink: %v, %s", err, output)
	}

	witness, _, _ := strings.Cut(names(t, root), " ")
	if !strings.HasPrefix(witness, retirementPrefix) {
		t.Fatalf("missing displaced record: %s", names(t, root))
	}
	check := func() {
		t.Helper()
		if got := names(t, root); got != witness+" "+intentFile+" "+readyFile {
			t.Fatalf("unexpected records after interrupted retirement: %s", got)
		}
		if content(t, root, witness) != prior || content(t, root, readyFile) != ready || content(t, root, intentFile) != pending {
			t.Fatal("interrupted exchange bytes changed")
		}
	}
	check()
	if owner, err := New().Claim(root); err == nil {
		owner.Release()
		t.Fatal("fresh owner crossed interrupted retirement")
	}
	check()
	fresh := settleMachine{folder: settleFolder{root: root}, runs: "source"}
	if got, _ := fresh.start(t, New()); got != "UPDATE_RECOVERY_UNAVAILABLE" {
		t.Fatalf("fresh recovery returned %s", got)
	}
	check()
}
