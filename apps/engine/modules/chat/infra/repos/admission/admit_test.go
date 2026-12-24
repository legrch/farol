//go:build darwin || linux

package admission

import (
	"bufio"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/repo"
)

func TestAdmitWritesTheSharedVectors(t *testing.T) {
	fixture := shared(t)
	if fixture.Record.MaximumBytes != maximum {
		t.Fatal("maximum", fixture.Record.MaximumBytes)
	}
	mode := func(path string) string {
		info, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		return "0" + strconv.FormatUint(uint64(info.Mode().Perm()), 8)
	}
	for _, vector := range fixture.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			root := records(t)
			key := keyOf(vector.Key)
			if got := admit(openNow(t, root), key, vector.IntentSha256); got != repo.TurnAdmitted {
				t.Fatal(got)
			}
			entries, err := os.ReadDir(root)
			if err != nil || len(entries) != 1 || entries[0].Name() != vector.File {
				t.Fatal(entries, err)
			}
			content, err := os.ReadFile(filepath.Join(root, vector.File))
			if err != nil || string(content) != vector.Content {
				t.Fatalf("%q %v", content, err)
			}
			if mode(filepath.Join(root, vector.File)) != fixture.Record.FileMode || mode(root) != fixture.Record.DirectoryMode {
				t.Fatal("modes")
			}
			if got := admit(openNow(t, root), key, vector.IntentSha256); got != repo.TurnReplayed {
				t.Fatal(got)
			}
			if got := admit(openNow(t, root), key, intentA); got != repo.TurnConflict {
				t.Fatal(got)
			}
		})
	}
}

func TestAdmitReadsTheSharedCases(t *testing.T) {
	fixture := shared(t)
	for _, c := range fixture.Reading.Cases {
		t.Run(c.Name, func(t *testing.T) {
			// Mode 0000 does not stop the superuser.
			if c.Mode == "0000" && os.Geteuid() == 0 {
				t.Skip("superuser")
			}
			root := records(t)
			key := keyOf("turn-read")
			file, target := fileOf(root, key), filepath.Join(filepath.Dir(root), "target.json")
			if err := os.Mkdir(root, 0o700); err != nil {
				t.Fatal(err)
			}
			var mode uint64
			switch c.Kind {
			case "directory":
				if err := os.Mkdir(file, 0o700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				if c.Content != nil {
					if err := os.WriteFile(target, []byte(*c.Content), 0o600); err != nil {
						t.Fatal(err)
					}
				}
				if err := os.Symlink(target, file); err != nil {
					t.Fatal(err)
				}
			case "file":
				var err error
				if mode, err = strconv.ParseUint(c.Mode, 8, 32); err != nil {
					t.Fatal(err)
				}
				if err := errors.Join(os.WriteFile(file, []byte(*c.Content), 0o600), os.Chmod(file, fs.FileMode(mode))); err != nil {
					t.Fatal(err)
				}
			default:
				t.Fatal("unknown kind", c.Kind)
			}
			if got := admit(openNow(t, root), key, fixture.Reading.IntentSha256); got != c.Expect {
				t.Fatal(got, "want", c.Expect)
			}
			// Reading changes nothing, whatever it concluded.
			switch c.Kind {
			case "file":
				info, err := os.Lstat(file)
				if err != nil || info.Mode().Perm() != fs.FileMode(mode) {
					t.Fatal("mode", err)
				}
				if err := os.Chmod(file, 0o600); err != nil {
					t.Fatal(err)
				}
				if content, err := os.ReadFile(file); err != nil || string(content) != *c.Content {
					t.Fatal("content", err)
				}
			case "symlink":
				info, err := os.Lstat(file)
				if err != nil || info.Mode()&fs.ModeSymlink == 0 {
					t.Fatal("link", err)
				}
				content, err := os.ReadFile(target)
				if c.Content == nil && !errors.Is(err, fs.ErrNotExist) || c.Content != nil && string(content) != *c.Content {
					t.Fatal("target", err)
				}
			}
		})
	}
}

// A pipe under a record name must neither be read nor waited for.
func TestAdmitNeverWaitsForAPipe(t *testing.T) {
	for _, writer := range []bool{false, true} {
		root := records(t)
		key := keyOf("turn-a")
		if err := errors.Join(os.Mkdir(root, 0o700), syscall.Mkfifo(fileOf(root, key), 0o600)); err != nil {
			t.Fatal(err)
		}
		if writer {
			held, err := os.OpenFile(fileOf(root, key), os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			defer held.Close()
			if _, err := held.Write(encode(intentA)); err != nil {
				t.Fatal(err)
			}
		}
		if got := admit(openNow(t, root), key, intentA); got != repo.TurnUnknown {
			t.Fatal(writer, got)
		}
	}
}

func TestAdmitRefusesBeforeTouchingAnything(t *testing.T) {
	good := keyOf("turn-a")
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	for name, c := range map[string]struct {
		ctx         context.Context
		key, intent string
	}{
		"empty key":       {context.Background(), "", intentA},
		"short key":       {context.Background(), good[1:], intentA},
		"long key":        {context.Background(), good + "a", intentA},
		"upper key":       {context.Background(), strings.ToUpper(good), intentA},
		"traversing key":  {context.Background(), "../" + good[3:], intentA},
		"empty intent":    {context.Background(), good, ""},
		"upper intent":    {context.Background(), good, strings.ToUpper(intentA)},
		"unquoted intent": {context.Background(), good, intentA[2:] + `"}`},
		"cancelled":       {cancelled, good, intentA},
	} {
		root := records(t)
		store := openNow(t, root)
		if got := store.Admit(c.ctx, c.key, c.intent); got != repo.TurnUnavailable {
			t.Error(name, got)
		}
		if _, err := os.Lstat(root); !errors.Is(err, fs.ErrNotExist) {
			t.Error(name, "touched the directory", err)
		}
	}
}

// Every step of an admission fails once: the answer, what is left, and what the
// repeat hears. No repeat is admitted unless nothing had been created.
func TestAdmitFaultAtEveryStep(t *testing.T) {
	type fault struct {
		step   string
		answer repo.TurnAdmission
		disk   string
		repeat repo.TurnAdmission
	}
	table := []fault{
		{"directoryOpen", repo.TurnUnavailable, "absent", repo.TurnAdmitted},
		{"open", repo.TurnUnavailable, "absent", repo.TurnAdmitted},
		// Nothing was created, but the lookup cannot prove it.
		{"open+lookup", repo.TurnUnknown, "absent", repo.TurnAdmitted},
		{"lock", repo.TurnUnavailable, "absent", repo.TurnAdmitted},
		{"created", repo.TurnUnknown, "empty", repo.TurnUnknown},
		{"created+lookup", repo.TurnUnknown, "empty", repo.TurnUnknown},
		{"write", repo.TurnUnknown, "empty", repo.TurnUnknown},
		{"writePart", repo.TurnUnknown, "partial", repo.TurnUnknown},
		{"fileSync", repo.TurnUnknown, "complete", repo.TurnReplayed},
		{"fileClose", repo.TurnUnknown, "complete", repo.TurnReplayed},
		{"directorySync", repo.TurnUnknown, "complete", repo.TurnReplayed},
		{"directorySynced", repo.TurnUnknown, "complete", repo.TurnReplayed},
	}
	// The shared steps leave what the fixture states. Its directory open follows
	// the create in TypeScript and precedes it here, so nothing is left.
	for _, stated := range shared(t).WriteFailures {
		index := slices.IndexFunc(table, func(f fault) bool { return f.step == stated.Step })
		if index < 0 {
			t.Fatal("unhandled step", stated.Step)
		}
		if stated.Step != "directoryOpen" && (table[index].disk != stated.Disk || table[index].repeat != stated.Repeat) {
			t.Fatal("differs from the fixture", stated.Step)
		}
	}
	for _, f := range table {
		t.Run(f.step, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-a")
			store := openNow(t, root)
			interceptAll(store, f.step)
			if got := admit(store, key, intentA); got != f.answer {
				t.Fatal("answer", got)
			}
			if got := onDisk(t, root, key); got != f.disk {
				t.Fatal("disk", got)
			}
			if got := admit(openNow(t, root), key, intentA); got != f.repeat {
				t.Fatal("repeat", got)
			}
		})
	}
}

// A process killed at each step leaves a record that refuses the repeat, or
// nothing at all.
func TestAdmitProcessKilledAtEveryStep(t *testing.T) {
	for _, c := range []struct {
		step, disk string
		repeat     repo.TurnAdmission
	}{
		{"directoryOpen", "absent", repo.TurnAdmitted},
		{"open", "absent", repo.TurnAdmitted},
		{"created", "empty", repo.TurnUnknown},
		{"write", "empty", repo.TurnUnknown},
		{"writePart", "partial", repo.TurnUnknown},
		{"fileSync", "complete", repo.TurnReplayed},
		{"fileClose", "complete", repo.TurnReplayed},
		{"directorySync", "complete", repo.TurnReplayed},
		{"directorySynced", "complete", repo.TurnReplayed},
	} {
		t.Run(c.step, func(t *testing.T) {
			root := records(t)
			key := keyOf("turn-a")
			kill(t, root, "admit", c.step)
			if got := onDisk(t, root, key); got != c.disk {
				t.Fatal("disk", got)
			}
			if got := admit(openNow(t, root), key, intentA); got != c.repeat {
				t.Fatal("repeat", got)
			}
		})
	}
}

func exactlyOne(t *testing.T, key int, answers []repo.TurnAdmission) {
	t.Helper()
	admitted := 0
	for _, answer := range answers {
		switch answer {
		case repo.TurnAdmitted:
			admitted++
		// The lock keeps a loser from a record that is still being written.
		case repo.TurnReplayed:
		default:
			t.Fatal(key, answers)
		}
	}
	if admitted != 1 {
		t.Fatal(key, answers)
	}
}

func TestAdmitConcurrentCallsAdmitExactlyOne(t *testing.T) {
	root := records(t)
	one := openNow(t, root)
	stores := []*Repository{one, one, one, one, openNow(t, root), openNow(t, root), openNow(t, root), openNow(t, root)}
	for round := range 40 {
		key := keyOf(strconv.Itoa(round))
		answers := make([]repo.TurnAdmission, len(stores))
		start := make(chan struct{})
		var done sync.WaitGroup
		for i, store := range stores {
			done.Add(1)
			go func() {
				defer done.Done()
				<-start
				answers[i] = admit(store, key, intentA)
			}()
		}
		close(start)
		done.Wait()
		exactlyOne(t, round, answers)
	}
}

// Every call takes one lock, so admissions of different keys queue behind it.
func TestAdmitManyDifferentKeysAtOnce(t *testing.T) {
	root := records(t)
	stores := []*Repository{openNow(t, root), openNow(t, root), openNow(t, root), openNow(t, root)}
	answers := make([]repo.TurnAdmission, 32)
	start := make(chan struct{})
	var done sync.WaitGroup
	for i := range answers {
		done.Add(1)
		go func() {
			defer done.Done()
			<-start
			answers[i] = admit(stores[i%len(stores)], keyOf(strconv.Itoa(i)), intentA)
		}()
	}
	close(start)
	done.Wait()
	for i, got := range answers {
		if got != repo.TurnAdmitted || onDisk(t, root, keyOf(strconv.Itoa(i))) != "complete" {
			t.Error(i, got)
		}
	}
}

const contended = 200

func TestAdmitTwoProcessesAdmitExactlyOne(t *testing.T) {
	root := records(t)
	type process struct {
		command *exec.Cmd
		start   io.WriteCloser
		output  *bufio.Reader
	}
	var processes [2]process
	for i := range processes {
		command := childCommand(root, "race", "")
		start, err := command.StdinPipe()
		if err != nil {
			t.Fatal(err)
		}
		output, err := command.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := command.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = command.Process.Kill() })
		processes[i] = process{command, start, bufio.NewReader(output)}
	}
	// Both are running before either may begin.
	for _, p := range processes {
		if line, err := p.output.ReadString('\n'); err != nil || line != "ready\n" {
			t.Fatal(line, err)
		}
	}
	for _, p := range processes {
		if err := p.start.Close(); err != nil {
			t.Fatal(err)
		}
	}
	var answers [2][]string
	for i, p := range processes {
		rest, err := io.ReadAll(p.output)
		if err != nil {
			t.Fatal(err)
		}
		if err := p.command.Wait(); err != nil {
			t.Fatal(err)
		}
		if answers[i] = strings.Fields(string(rest)); len(answers[i]) != contended {
			t.Fatal(i, len(answers[i]))
		}
	}
	for key := range contended {
		exactlyOne(t, key, []repo.TurnAdmission{repo.TurnAdmission(answers[0][key]), repo.TurnAdmission(answers[1][key])})
	}
}

const (
	childRoot = "ADMISSION_CHILD_ROOT"
	childCall = "ADMISSION_CHILD_CALL"
	childStep = "ADMISSION_CHILD_STEP"
)

func childCommand(root, call, step string) *exec.Cmd {
	command := exec.Command(os.Args[0], "-test.run=^$")
	command.Env = append(os.Environ(), childRoot+"="+root, childCall+"="+call, childStep+"="+step)
	command.Stderr = os.Stderr
	return command
}

// kill runs one call in a process that dies at the step, and checks that it did.
func kill(t *testing.T, root, call, step string) {
	t.Helper()
	err := childCommand(root, call, step).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal("the child was not killed", err)
	}
	if status, ok := exit.Sys().(syscall.WaitStatus); !ok || !status.Signaled() || status.Signal() != syscall.SIGKILL {
		t.Fatal("the child was not killed", err)
	}
}
