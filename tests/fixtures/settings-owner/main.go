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

	"github.com/legrch/farol/tests/support/settingsfixture"

	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	settingsrepo "github.com/legrch/farol/apps/engine/modules/computer/infra/repos/settings"
	systemclock "github.com/legrch/farol/pkg/clock"
)

// alone is every owner around the document in a process that has none.
type alone struct{}

func (alone) Withdraw(context.Context) (peerport.DocumentPublisher, error) { return alone{}, nil }
func (alone) Publish(context.Context, peerport.PublishParams) (bool, error) {
	return true, nil
}
func (alone) Served() settings.Served { return settings.Served{Kind: settings.ServedNone} }
func (alone) Amend(context.Context, peerport.AmendParams) (bool, error) {
	return false, nil
}
func (alone) Hold(context.Context) error { return nil }
func (alone) Changed(context.Context, peerport.ChangedParams) (bool, error) {
	return false, nil
}

// HasApproval says that a missing file is a lost one: nothing is saved over none.
func (alone) HasApproval(context.Context) (bool, error) { return true, nil }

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

var statuses = map[settingscap.Status]string{
	settingscap.Done:    "done",
	settingscap.Refused: "refused",
	settingscap.Unknown: "unknown",
}

func change(ctx context.Context, root string, in asked) (answer, error) {
	made, err := request.Asked{
		Kind:     in.Kind,
		Now:      in.Now,
		Revision: in.Revision,
		Input:    []byte(in.Input),
	}.Command("")
	if err != nil {
		return answer{
			Status: "refused",
			Code:   "SETTINGS_INPUT_INVALID",
		}, nil
	}
	file, err := settingsrepo.Open(root)
	if err != nil {
		return answer{}, err
	}
	owner := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		Documents: file,
		History:   alone{},
		Tasks:     alone{},
		IDs:       fixtureIDs(func() string { return "" }),
		Deadlines: systemclock.System{},
	}))
	owner.Attach(alone{})
	owner.Initialize(ctx, false)
	outcome := owner.Change(ctx, made)
	return answer{
		Status: statuses[outcome.Status],
		Code:   outcome.Code,
	}, nil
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

type fixtureIDs func() string

func (f fixtureIDs) NewID() string {
	return f()
}
