// The Go owner of the settings document over one state folder, for a test that
// stands a saved state up. The product's route refuses these changes, because
// other owners of Go make them: this makes one directly while no core holds the
// file. It serves no approval and starts nothing.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
)

// alone is every owner around the document in a process that has none.
type alone struct{}

func (alone) Withdraw(context.Context) (peer.DocumentPublisher, error) { return alone{}, nil }
func (alone) Publish(context.Context, *document.Object, *settings.Controls) (bool, error) {
	return true, nil
}
func (alone) Served() settings.Served { return settings.Served{Kind: settings.ServedNone} }
func (alone) Amend(context.Context, *document.Object, *settings.Controls) (bool, error) {
	return false, nil
}
func (alone) Hold(context.Context) error { return nil }
func (alone) Changed(context.Context, *document.Object, *document.Object) (bool, error) {
	return false, nil
}
func (alone) Ready(context.Context, uint64, any) bool { return true }

// Approved says that a missing file is a lost one: nothing is saved over none.
func (alone) Approved(context.Context) (bool, error) { return true, nil }

type asked struct {
	Kind     string  `json:"kind"`
	Now      string  `json:"now"`
	Input    string  `json:"input"`
	Revision *uint64 `json:"revision"`
}

type answer struct {
	Status string `json:"status"`
	Code   string `json:"code,omitempty"`
}

var statuses = map[settingscap.Status]string{settingscap.Done: "done", settingscap.Refused: "refused", settingscap.Unknown: "unknown"}

// routeKind is a route to save. No change of the wire saves one: its one writer
// proves it first, so this takes the owner's write itself.
const routeKind = "codexRoute"

// run makes one change that was read.
type run func(context.Context, *settingscap.Capability) (settingscap.Outcome, error)

func command(in asked) (run, error) {
	if in.Kind != routeKind {
		change, err := request.Asked{Kind: in.Kind, Now: in.Now, Revision: in.Revision, Input: []byte(in.Input)}.Command("")
		return func(ctx context.Context, owner *settingscap.Capability) (settingscap.Outcome, error) {
			return owner.Change(ctx, change), nil
		}, err
	}
	value, err := document.Decode([]byte(in.Input))
	if err != nil {
		return nil, err
	}
	route, err := document.Input(routeKind, value)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, owner *settingscap.Capability) (settingscap.Outcome, error) {
		return owner.Route(ctx, route, in.Revision, in.Now), nil
	}, nil
}

func change(ctx context.Context, root string, in asked) (answer, error) {
	made, err := command(in)
	if err != nil {
		return answer{Status: "refused", Code: "SETTINGS_INPUT_INVALID"}, nil
	}
	file, err := settingsrepo.Open(root)
	if err != nil {
		return answer{}, err
	}
	owner := settingscap.New(settingscap.Deps{Documents: file, History: alone{}, Tasks: alone{}, Models: alone{},
		NewID: func() string { return "" }, WithTimeout: context.WithTimeout})
	owner.Attach(alone{})
	owner.Initialize(ctx, false)
	outcome, err := made(ctx, owner)
	if err != nil {
		return answer{}, err
	}
	return answer{Status: statuses[outcome.Status], Code: outcome.Code}, nil
}

func serve(ctx context.Context, args []string, input io.Reader, output io.Writer) error {
	if len(args) == 2 && args[1] == "inspect" {
		if _, err := os.Lstat(args[0]); errors.Is(err, os.ErrNotExist) {
			return nil
		}
		file, err := settingsrepo.Open(args[0])
		if err != nil {
			return err
		}
		saved, err := file.Existing()
		if errors.Is(err, domain.ErrSettingsTooLarge) {
			return domain.ErrSettingsCorrupt
		}
		if err != nil {
			return err
		}
		if saved == nil {
			return nil
		}
		_, err = output.Write(document.File(saved))
		return err
	}
	if len(args) != 1 {
		return errors.New("one state folder")
	}
	var in asked
	if err := json.NewDecoder(input).Decode(&in); err != nil {
		return err
	}
	out, err := change(ctx, args[0], in)
	if err != nil {
		return err
	}
	return json.NewEncoder(output).Encode(out)
}

func main() {
	if err := serve(context.Background(), os.Args[1:], os.Stdin, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
