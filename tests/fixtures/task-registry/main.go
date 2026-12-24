// Command task-registry is a controlled test peer, never an application entry.
// It serves the real task.registry methods over the real service, file and
// lease, composed as boot composes them, so that the desktop's client can be
// held to them where `farol serve` cannot start: its native profile is macOS
// only. No window, provider or installed profile is opened.
package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	owner "github.com/legrch/farol/apps/engine/modules/task/app/services/registry"
	desktopadapter "github.com/legrch/farol/apps/engine/modules/task/desktop/registry"
	"github.com/legrch/farol/apps/engine/modules/task/infra/id"
	"github.com/legrch/farol/apps/engine/modules/task/infra/lease"
	repository "github.com/legrch/farol/apps/engine/modules/task/infra/repos/registry"
	"github.com/legrch/farol/pkg/clock"
	desktopserver "github.com/legrch/farol/pkg/server"
)

const fixtureBuild = "task-registry-cpu"

func compose(profile, directory string, diagnostic io.Writer) (*desktopserver.Server, *owner.Service, error) {
	files, err := repository.New(filepath.Join(directory, "live-tasks"))
	if err != nil {
		return nil, nil, err
	}
	admission, err := lease.NewAdmission(directory, fixtureBuild)
	if err != nil {
		return nil, nil, err
	}
	service := owner.New(owner.Dependencies{Repository: files, Lease: admission, Clock: clock.System{}, IDs: id.Random{}, Log: log.New(diagnostic, "", 0), Gate: &sync.Mutex{}})
	server, err := desktopserver.New(desktopserver.Config{BuildID: fixtureBuild, ProfileID: profile, Generation: "task-registry-generation", Methods: desktopadapter.Methods(service)})
	if err != nil {
		return nil, nil, err
	}
	return server, service, nil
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

func run(args []string, in io.ReadCloser, out io.WriteCloser, diagnostic io.Writer) int {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	server, service, err := compose(option(args, "--profile"), option(args, "--state-directory"), diagnostic)
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	err = server.Serve(ctx, in, out)
	if _, closeErr := service.Close(context.Background(), owner.CloseCommand{}); err != nil || closeErr != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
