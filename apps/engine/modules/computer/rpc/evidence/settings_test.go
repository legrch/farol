package evidence

import (
	"context"
	"errors"
	"testing"

	settings "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

type owner struct {
	result *settings.SnapshotResult
	err    error
}

func (o owner) Snapshot(context.Context, settings.SnapshotQuery) (*settings.SnapshotResult, error) {
	return o.result, o.err
}

func TestSettingsAreTheOwners(t *testing.T) {
	d := document.New()
	got, code, err := Settings{owner{result: &settings.SnapshotResult{Document: d, Error: "SETTINGS_UNSAFE"}}}.Shown(t.Context())
	if got != d || code != "SETTINGS_UNSAFE" || err != nil {
		t.Fatal(got, code, err)
	}
	if got, code, err := (Settings{owner{err: errors.New("closed")}}).Shown(t.Context()); got != nil || code != "" || err == nil {
		t.Fatal(got, code, err)
	}
}
