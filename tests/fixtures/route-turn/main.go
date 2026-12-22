// Command route-turn is a controlled test peer, never an application entry. It
// serves the real chat.route and task.registry methods over the real services,
// files and lease, with the turn service composed and closed by the functions
// boot composes and closes it with, so that the desktop's bridge can be held to
// them where `farol serve` cannot start: its native profile is macOS only. No
// window, provider or installed profile is opened.
//
// ROUTE_TURN_EXPIRY_MS makes every turn's lifetime pass after that long.
// ROUTE_TURN_FAULTS names a folder that fails the saves of the live tasks: while
// it has a file "hold" a save waits, and with a file "unconfirmed" a save is made
// and cannot be confirmed.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/legrch/farol/boot/container"
	chatclient "github.com/legrch/farol/modules/chat/app/ports/client"
	chatclock "github.com/legrch/farol/modules/chat/infra/clock"
	taskrepo "github.com/legrch/farol/modules/task/app/ports/repo"
	owner "github.com/legrch/farol/modules/task/app/services/registry"
	desktopadapter "github.com/legrch/farol/modules/task/desktop/registry"
	stored "github.com/legrch/farol/modules/task/domain/registry"
	"github.com/legrch/farol/modules/task/infra/id"
	"github.com/legrch/farol/modules/task/infra/lease"
	repository "github.com/legrch/farol/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/transport/desktop"
)

const fixtureBuild = "route-turn-cpu"

// hurried rings a lifetime's alarm after delay, and its time has then passed
// what the alarm was set for.
type hurried struct {
	chatclock.System
	delay time.Duration
	mu    sync.Mutex
	ahead time.Duration
}

func (h *hurried) Now() time.Time {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.System.Now().Add(h.ahead)
}

func (h *hurried) After(d time.Duration, run func()) chatclient.Alarm {
	return time.AfterFunc(h.delay, func() {
		h.mu.Lock()
		h.ahead += d
		h.mu.Unlock()
		run()
	})
}

func turnClock(expiry string) chatclient.Clock {
	millis, err := strconv.Atoi(expiry)
	if err != nil || millis < 1 {
		return chatclock.System{}
	}
	return &hurried{delay: time.Duration(millis) * time.Millisecond}
}

// faults is the live tasks' repository whose saves the folder can fail.
type faults struct {
	taskrepo.Registry
	folder string
}

func (f faults) Own(ctx context.Context) (taskrepo.Owned, bool, error) {
	owned, busy, err := f.Registry.Own(ctx)
	if owned == nil {
		return owned, busy, err
	}
	return faulty{owned, f.folder}, busy, err
}

type faulty struct {
	taskrepo.Owned
	folder string
}

func (f faulty) has(name string) bool {
	_, err := os.Stat(filepath.Join(f.folder, name))
	return f.folder != "" && err == nil
}

func (f faulty) Save(ctx context.Context, state stored.Stored, at time.Time, hold taskrepo.Hold) error {
	for f.has("hold") {
		time.Sleep(10 * time.Millisecond)
	}
	err := f.Owned.Save(ctx, state, at, hold)
	if err == nil && f.has("unconfirmed") {
		return taskrepo.ErrRegistryUnknown
	}
	return err
}

func (f faulty) Confirm(ctx context.Context, next stored.Stored, previous *stored.Stored) error {
	if f.has("unconfirmed") {
		return taskrepo.ErrRegistryUnknown
	}
	return f.Owned.Confirm(ctx, next, previous)
}

// compose is the server and the one step that closes what it serves. Without a
// state directory nothing has a file, as in `farol serve`.
func compose(profile, directory string, set settings, diagnostic io.Writer) (*desktop.Server, desktop.Step, error) {
	parts := owner.Dependencies{Clock: clock.System{}, IDs: id.Random{}, Log: log.New(diagnostic, "", 0), Gate: &sync.Mutex{}}
	state := func(build func(string) error) error {
		if directory == "" {
			return nil
		}
		return build(directory)
	}
	err := state(func(directory string) (err error) {
		files, err := repository.New(filepath.Join(directory, "live-tasks"))
		if err != nil {
			return err
		}
		parts.Repository = faults{files, set.faults}
		parts.Lease, err = lease.NewAdmission(directory, fixtureBuild)
		return err
	})
	if err != nil {
		return nil, nil, err
	}
	tasks := owner.New(parts)
	turns, err := container.Turns(state, tasks, turnClock(set.expiry))
	if err != nil {
		return nil, nil, err
	}
	methods, err := desktop.Merge(desktopadapter.Methods(tasks), turns.Methods())
	if err != nil {
		return nil, nil, err
	}
	server, err := desktop.New(desktop.Config{BuildID: fixtureBuild, ProfileID: profile, Generation: "route-turn-generation", Methods: methods})
	if err != nil {
		return nil, nil, err
	}
	return server, container.CloseTasks(turns, tasks), nil
}

// option is the value of one launch argument. The client passes the whole list
// of a native launch; the fixture takes only what it serves with.
func option(args []string, name string) string {
	i := slices.Index(args, name)
	if i < 0 || i+1 >= len(args) {
		return ""
	}
	return args[i+1]
}

// settings are what a test asks of the fixture.
type settings struct{ expiry, faults string }

func run(args []string, set settings, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	server, closing, err := compose(option(args, "--profile"), option(args, "--state-directory"), set, diagnostic)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	err = server.Serve(ctx, in, out)
	if closeErr := closing(); err != nil || closeErr != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() {
	set := settings{expiry: os.Getenv("ROUTE_TURN_EXPIRY_MS"), faults: os.Getenv("ROUTE_TURN_FAULTS")}
	os.Exit(run(os.Args[1:], set, os.Stdin, os.Stdout, os.Stderr))
}
