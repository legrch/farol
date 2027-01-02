//go:build darwin || linux

package boundary

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	selectionclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/selection"
)

func TestNativeBoundaryRefusesAScratchReplacedWhileTheExecutableIsHashed(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	boundary := NativeBoundary()
	probe := &steppingContext{Context: context.Background()}
	if err := boundary.Verify(probe, s); err != nil {
		t.Fatal("original scratch was refused", err)
	}
	// The last consultation follows every check; the one before it is in the
	// hashing loop, after the first look at the scratch.
	replaced := false
	swap := &steppingContext{
		Context: context.Background(),
		at:      probe.calls - 1,
		step: func() {
			replaced = os.Rename(s.ScratchRoot, s.ScratchRoot+".original") == nil && os.Mkdir(s.ScratchRoot, 0700) == nil
		},
	}
	if err := boundary.Verify(swap, s); !replaced || !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("scratch replaced during verification was accepted", replaced, err)
	}
}

func TestNativeBoundaryRefusesAScratchReplacedBeforeItsFirstVerification(t *testing.T) {
	ctx := context.Background()
	s, retain := pinnedScratchSelection(t)
	if err := NativeBoundary().Verify(ctx, s); err != nil {
		t.Fatal("original scratch was refused", err)
	}
	for name, change := range map[string]func(*selectionclient.Selection){
		"device": func(s *selectionclient.Selection) { s.ScratchDevice++ },
		"inode":  func(s *selectionclient.Selection) { s.ScratchInode++ },
	} {
		crossed := s
		change(&crossed)
		if err := NativeBoundary().Verify(ctx, crossed); !errors.Is(err, domain.ErrIdentity) {
			t.Error("crossed scratch identity accepted", name, err)
		}
	}
	// Keep the original inode alive so the replacement cannot reuse it.
	if err := os.Rename(s.ScratchRoot, s.ScratchRoot+".original"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(s.ScratchRoot, 0700); err != nil {
		t.Fatal(err)
	}
	boundary := NativeBoundary()
	if err := boundary.Verify(ctx, s); !errors.Is(err, domain.ErrIdentity) {
		t.Error("replaced scratch became the first baseline", err)
	}
	process, err := boundary.Launch(ctx, s)
	if process != nil {
		*retain = true
		closed := process.Close()
		wait, cancel := context.WithTimeout(ctx, 12*time.Second)
		defer cancel()
		*retain = errors.Join(closed, process.Wait(wait)) != nil
		t.Fatal("proxy launched into a replaced scratch")
	}
	if !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("replaced scratch launch was not refused", err)
	}
}

func TestNativeBoundaryReadsTheExecutableOnlyWhereItMust(t *testing.T) {
	s, retain := paddedSelection(t)
	b := NativeBoundary()
	// Written just now: its times cannot stand for its bytes yet.
	if first, again := consulted(t, b, s), consulted(t, b, s); again < first {
		t.Fatal("rested on a file written just now", first, again)
	}
	settle()
	read := consulted(t, b, s)
	if rested := consulted(t, b, s); read-rested < 30 {
		t.Fatal("read an unchanged file again", read, rested)
	}
	if other := consulted(t, NativeBoundary(), s); other != read {
		t.Fatal("one boundary's measurement served another", read, other)
	}
	probe := &steppingContext{Context: context.Background()}
	process, err := b.Launch(probe, s)
	if err != nil {
		t.Fatal(err)
	}
	// The image refuses these arguments and leaves at once, so nothing is signalled.
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	*retain = errors.Join(process.Wait(ctx), process.Close()) != nil
	if *retain {
		t.Fatal("child outcome unknown")
	}
	if probe.calls < read {
		t.Fatal("started bytes it had not just read", read, probe.calls)
	}
	// The same bytes under new times are read again and accepted.
	now := time.Now()
	if err := os.Chtimes(s.ExecutablePath, now, now); err != nil {
		t.Fatal(err)
	}
	if again := consulted(t, b, s); again != read {
		t.Fatal("rested on a touched file", read, again)
	}
}

// What one composition read serves all of its boundaries. What a boundary saw
// of the socket stays its own.
func TestNativeBoundariesOfOneCompositionShareOnlyTheReading(t *testing.T) {
	s, _ := paddedSelection(t)
	settle()
	boundary, reads := NativeBoundaries()
	grant, client := boundary(), boundary()
	ctx := context.Background()
	if err := errors.Join(grant.Verify(ctx, s), client.Verify(ctx, s)); err != nil || reads() != 1 {
		t.Fatal("one file was read per boundary", reads(), err)
	}
	// Another socket takes the name, as after a restart of the app server.
	if err := os.Rename(s.SocketPath, s.SocketPath+".old"); err != nil {
		t.Fatal(err)
	}
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	if err := grant.Verify(ctx, s); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("a boundary forgot the socket it had seen", err)
	}
	if err := boundary().Verify(ctx, s); err != nil || reads() != 1 {
		t.Fatal("a new boundary inherited another's socket, or read again", reads(), err)
	}
}

func TestJournalChecksFoldersWithoutChangingThePinnedSocket(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	ctx := context.Background()
	b := NativeBoundary().(*nativeBoundary)
	if err := b.Verify(ctx, s); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(s.SocketPath, s.SocketPath+".old"); err != nil {
		t.Fatal(err)
	}
	check := func() {
		t.Helper()
		if err := b.VerifyJournal(ctx, s); err != nil {
			t.Fatal(err)
		}
		if err := b.Verify(ctx, s); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal("journal access changed provider authority", err)
		}
	}
	check()
	listener, err := net.Listen("unix", s.SocketPath)
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	check()
	if err := os.Rename(s.Binding.Project.GitCommonDirectory, s.Binding.Project.GitCommonDirectory+".old"); err != nil {
		t.Fatal(err)
	}
	if err := b.VerifyJournal(ctx, s); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("accepted a detached project", err)
	}
}

func TestNativeBoundaryRefusesAChangedExecutableItHadRead(t *testing.T) {
	// Each change keeps the size and the modification time.
	changes := map[string]func(path string, data []byte, at time.Time) error{
		"written in place": func(path string, data []byte, at time.Time) error {
			return errors.Join(os.WriteFile(path, data, 0700), os.Chtimes(path, at, at))
		},
		"path swapped": func(path string, data []byte, at time.Time) error {
			return errors.Join(os.WriteFile(path+".new", data, 0700), os.Chtimes(path+".new", at, at), os.Rename(path+".new", path))
		},
	}
	selections := map[string]selectionclient.Selection{}
	for name := range changes {
		selections[name], _ = paddedSelection(t)
	}
	settle()
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			s, b := selections[name], NativeBoundary()
			read := consulted(t, b, s)
			if rested := consulted(t, b, s); read-rested < 30 {
				t.Fatal("nothing was rested on, so this proves nothing", read, rested)
			}
			info, err := os.Stat(s.ExecutablePath)
			if err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(s.ExecutablePath)
			if err != nil {
				t.Fatal(err)
			}
			data[len(data)-1] = '!'
			if err := change(s.ExecutablePath, data, info.ModTime()); err != nil {
				t.Fatal(err)
			}
			if err := b.Verify(context.Background(), s); !errors.Is(err, domain.ErrIdentity) {
				t.Fatal("changed executable accepted", err)
			}
		})
	}
}

// What only stops is verified by the Codex it reaches. What may start a turn is
// refused in a folder that is no longer the one it was approved for.
func TestNativeBoundaryVerifiesAStopWithoutItsFolder(t *testing.T) {
	head := func(s selectionclient.Selection) string {
		return filepath.Join(s.Binding.Project.GitCommonDirectory, "HEAD")
	}
	for name, tc := range map[string]struct {
		change func(selectionclient.Selection) error
		stops  bool
	}{
		"a branch name that is not followed": {func(s selectionclient.Selection) error {
			return os.WriteFile(head(s), []byte("ref: refs/heads/fix#12\n"), 0600)
		}, true},
		"no HEAD": {func(s selectionclient.Selection) error { return os.Remove(head(s)) }, true},
		"a moved folder": {func(s selectionclient.Selection) error {
			return os.Rename(s.Binding.Writer.Path, s.Binding.Writer.Path+"-moved")
		}, true},
		"another scratch": {func(s selectionclient.Selection) error { return os.Rename(s.ScratchRoot, s.ScratchRoot+"-moved") }, false},
		"no socket":       {func(s selectionclient.Selection) error { return os.Remove(s.SocketPath) }, false},
		"another executable": {func(s selectionclient.Selection) error {
			return os.WriteFile(s.ExecutablePath, []byte("#!/bin/bash\n"), 0700)
		}, false},
	} {
		s, _ := pinnedScratchSelection(t)
		stop := s
		stop.StopOnly = true
		for _, selected := range []selectionclient.Selection{s, stop} {
			if err := NativeBoundary().Verify(context.Background(), selected); err != nil {
				t.Fatal(name, "refused before the change", err)
			}
		}
		if err := tc.change(s); err != nil {
			t.Fatal(name, err)
		}
		if err := NativeBoundary().Verify(context.Background(), s); !errors.Is(err, domain.ErrIdentity) {
			t.Fatal(name, "a selection that may start a turn passed", err)
		}
		if err := NativeBoundary().Verify(context.Background(), stop); tc.stops != (err == nil) {
			t.Fatal(name, "a stop", err)
		}
	}
}

func TestNativeBoundaryHoldsToTheMeasuredServer(t *testing.T) {
	s, _ := pinnedScratchSelection(t)
	ctx := context.Background()
	s.Server = ServerOf(s.SocketPath)
	if s.Server == (codex.ServerIdentity{}) {
		t.Fatal("no server was measured")
	}
	if err := NativeBoundary().Verify(ctx, s); err != nil {
		t.Fatal(err)
	}
	other := s
	other.Server.Inode++
	// A boundary that has seen nothing refuses another server than the selected.
	if err := NativeBoundary().Verify(ctx, other); !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("another server than the measured one passed", err)
	}
	if p, err := NativeBoundary().Launch(ctx, other); p != nil || !errors.Is(err, domain.ErrIdentity) {
		t.Fatal("a proxy was started for another server", err)
	}
}
