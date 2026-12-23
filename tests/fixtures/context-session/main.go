// Command context-session is a controlled test peer, never an application
// entry. It serves the real chat.session methods over the real context owner and
// store, composed by the function boot composes them with, so that the desktop's
// bridge can be held to them where `farol serve` cannot start: its native
// profile is macOS only. No window, provider or installed profile is opened.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/legrch/farol/boot/container"
	"github.com/legrch/farol/transport/desktop"
)

// fixtureBuild is what a plain `go build` of the product calls itself, so that
// a client names the two alike.
const fixtureBuild = "development"

// compose is the server and the one step that closes what it serves. Without a
// state directory there is no store, as in `farol serve`.
func compose(profile, directory string) (*desktop.Server, desktop.Step, error) {
	contexts, err := container.Contexts(func(build func(string) error) error {
		if directory == "" {
			return nil
		}
		return build(directory)
	}, container.ContextFences)
	if err != nil {
		return nil, nil, err
	}
	server, err := desktop.New(desktop.Config{BuildID: fixtureBuild, ProfileID: profile, Generation: "context-session-generation", Methods: contexts.Methods()})
	if err != nil {
		return nil, nil, err
	}
	return server, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		return contexts.Seal(ctx)
	}, nil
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
	server, closing, err := compose(option(args, "--profile"), option(args, "--state-directory"))
	if err != nil {
		fmt.Fprintln(diagnostic, "fixture_composition_failed")
		return 2
	}
	err = server.Serve(context.Background(), in, out)
	if closeErr := closing(); err != nil || closeErr != nil {
		fmt.Fprintln(diagnostic, "fixture_server_failed")
		return 1
	}
	return 0
}

func main() { os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr)) }
