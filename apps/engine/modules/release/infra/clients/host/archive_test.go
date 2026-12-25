package host

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	service "github.com/legrch/farol/apps/engine/modules/release/app/services/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/download"
	"github.com/legrch/farol/apps/engine/modules/release/domain/selection"
	"github.com/legrch/farol/apps/engine/modules/release/infra/native/stage"
)

func head(size int) string {
	return "HTTP/1.1 200 OK\r\ncontent-length: " + strconv.Itoa(size) + "\r\n\r\n"
}

func TestADownloadThatOutlivesItsTime(t *testing.T) {
	for name, row := range map[string]struct{ sent, left string }{
		"unanswered": {"", "none"},
		"stalled":    {head(100) + "part", "empty"},
	} {
		t.Run(name, func(t *testing.T) {
			server := serve(t, func(connection net.Conn) {
				write(connection, row.sent)
				_, _ = connection.Read(make([]byte, 1))
			})
			c := server.client()
			c.archiveTime = 300 * time.Millisecond
			root := privateRoot(t)
			_, err := service.New(c, stage.New()).Download(t.Context(), service.DownloadCommand{
				Root: root, URL: archiveURL, Archive: download.Archive{Size: 100, SHA256: strings.Repeat("a", 64)},
			})
			var failure *download.Failure
			if !errors.As(err, &failure) || failure.Refusal != selection.DownloadTimedOut || failure.Unknown {
				t.Errorf("failure = %v", err)
			}
			if state, _ := left(t, root); state != row.left {
				t.Errorf("left %s", state)
			}
		})
	}
}

func TestACancelledDownloadLeavesAnEmptyFile(t *testing.T) {
	server := serve(t, func(connection net.Conn) {
		write(connection, head(100)+"part")
		_, _ = connection.Read(make([]byte, 1))
	})
	ctx, cancel := context.WithCancel(t.Context())
	root := privateRoot(t)
	_, err := service.New(server.client(), stage.New()).Download(ctx, service.DownloadCommand{
		Root: root, URL: archiveURL, Archive: download.Archive{Size: 100, SHA256: strings.Repeat("a", 64)},
		Progress: func(int64) { cancel() },
	})
	var failure *download.Failure
	if !errors.As(err, &failure) || failure.Refusal != selection.Interrupted || failure.Reason != download.ReasonCancelled || failure.Unknown {
		t.Errorf("failure = %v", err)
	}
	if state, _ := left(t, root); state != "empty" || len(server.requests()) != 1 {
		t.Errorf("left %s after %v", state, server.requests())
	}
}

const (
	childRoot    = "RELEASE_TRANSPORT_CHILD_ROOT"
	childAddress = "RELEASE_TRANSPORT_CHILD_ADDRESS"
	childTrust   = "RELEASE_TRANSPORT_CHILD_TRUST"
)

var killed = strings.Repeat("0123456789abcdef", 1<<16)

// TestDownloadChild is the process that the next test kills.
func TestDownloadChild(t *testing.T) {
	root := os.Getenv(childRoot)
	if root == "" {
		return // Only a child of TestAKilledDownloadIsFoundAsItWas downloads here.
	}
	result, err := service.New(trusting(os.Getenv(childAddress), []byte(os.Getenv(childTrust))), stage.New()).
		Download(t.Context(), service.DownloadCommand{Root: root, URL: archiveURL, Archive: archiveOf(killed)})
	t.Fatalf("the download ended: %+v %v", result, err)
}

// A process killed in the middle can clean nothing up. The next start finds one
// private file with the first part of the archive. It is not the archive, so
// nothing here empties or removes it, and a new download never writes to it.
func TestAKilledDownloadIsFoundAsItWas(t *testing.T) {
	part := len(killed) / 2
	server := serve(t, func(connection net.Conn) {
		write(connection, head(len(killed))+killed[:part])
		_, _ = connection.Read(make([]byte, 1))
	})
	root := privateRoot(t)
	child := exec.Command(os.Args[0], "-test.run=^TestDownloadChild$", "-test.timeout=60s")
	child.Env = append(os.Environ(), childRoot+"="+root, childAddress+"="+server.address, childTrust+"="+string(server.pem))
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- child.Wait() }()
	folder := filepath.Join(root, "github-updates")
	for until := time.Now().Add(30 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		found, _ := filepath.Glob(filepath.Join(folder, "*"))
		if len(found) == 1 {
			if info, err := os.Lstat(found[0]); err == nil && info.Size() == int64(part) {
				break
			}
		}
		if time.Now().After(until) {
			_ = child.Process.Kill()
			t.Fatalf("no part arrived: %v, child %v", found, <-exited)
		}
	}
	if err := child.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	<-exited
	if status, ok := child.ProcessState.Sys().(syscall.WaitStatus); !ok || status.Signal() != syscall.SIGKILL {
		t.Fatalf("the child ended by itself: %v", child.ProcessState)
	}

	state, text := left(t, root)
	if state != "whole" || text != killed[:part] {
		t.Fatalf("left %s of %d bytes", state, len(text))
	}
	found, _ := filepath.Glob(filepath.Join(folder, "*"))
	again := service.New(server.client(), stage.New())
	_, err := again.Reclaim(t.Context(), service.ReclaimCommand{Root: root, Handle: found[0], Archive: archiveOf(killed)})
	var failure *download.Failure
	if !errors.As(err, &failure) || failure.Refusal != selection.PackageMismatch || failure.Unknown {
		t.Errorf("reclaim = %v", err)
	}
	server.mu.Lock()
	server.reply = func(connection net.Conn) { write(connection, head(len(killed)), killed) }
	server.mu.Unlock()
	result, err := again.Download(t.Context(), service.DownloadCommand{Root: root, URL: archiveURL, Archive: archiveOf(killed)})
	if err != nil || result.Handle == found[0] {
		t.Fatalf("next download = %+v %v", result, err)
	}
	if partial, err := os.ReadFile(found[0]); err != nil || string(partial) != killed[:part] {
		t.Errorf("the part changed: %d bytes, %v", len(partial), err)
	}
	if whole, err := os.ReadFile(result.Handle); err != nil || string(whole) != killed {
		t.Errorf("the archive has %d bytes, %v", len(whole), err)
	}
	if _, err := again.Reclaim(t.Context(), service.ReclaimCommand{Root: root, Handle: result.Handle, Archive: archiveOf(killed)}); err != nil {
		t.Errorf("reclaim of the archive = %v", err)
	}
}
