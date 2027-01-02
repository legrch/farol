package model

import (
	"context"
	"errors"
	"testing"

	repoport "github.com/legrch/farol/apps/engine/modules/task/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

type fixture struct {
	text    string
	read    error
	save    error
	sweep   error
	backups error
	events  string
	saved   string
}

func (f *fixture) Close() {}
func (f *fixture) Read() (repoport.ConfigFile, error) {
	f.events += "read "
	return repoport.ConfigFile{Text: f.text}, f.read
}
func (f *fixture) Save(p repoport.SaveParams) error {
	f.events += "save "
	f.saved = p.Text
	if p.Before.Text != f.text {
		return errors.New("wrong version")
	}
	return f.save
}
func (f *fixture) Sweep() error { f.events += "sweep "; return f.sweep }
func (f *fixture) Backups(func(string) (string, error)) error {
	f.events += "backups"
	return f.backups
}

func TestRefusalOrder(t *testing.T) {
	const block = "# BEGIN FAROL MANAGED BLOCK — do not edit by hand\nx = 1\n# END FAROL MANAGED BLOCK\n"
	const selection = "# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand\nmodel = 'chatgpt'\n# END FAROL MANAGED MODEL_PROVIDER SELECTION\n"
	fault := errors.New("failed")
	for _, tc := range []struct {
		name   string
		file   fixture
		status string
		code   string
		events string
	}{
		{"link first", fixture{
			text: "# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand",
			read: domain.ErrConfigLink,
		}, "refused", "MODEL_CONFIG_SYMLINK", "read "},
		{"read", fixture{read: fault}, "refused", rollbackFailed, "read "},
		{"bad selection", fixture{text: "# BEGIN FAROL MANAGED MODEL_PROVIDER SELECTION — do not edit by hand\n" + block}, "refused", "MODEL_CONFIG_MALFORMED", "read "},
		{"bad block", fixture{text: selection + "# BEGIN FAROL MANAGED BLOCK — do not edit by hand"}, "refused", "MODEL_CONFIG_MALFORMED", "read "},
		{"link at save", fixture{
			text: block,
			save: domain.ErrConfigLink,
		}, "refused", "MODEL_CONFIG_SYMLINK", "read save "},
		{"changed before save", fixture{
			text: block,
			save: domain.ErrConfigChanged,
		}, "refused", rollbackFailed, "read save "},
		{"lost write", fixture{
			text: selection + block,
			save: fault,
		}, "unknown", rollbackUnknown, "read save "},
		{"sweep", fixture{
			text:  block,
			sweep: fault,
		}, "unknown", rollbackUnknown, "read save sweep backups"},
		{"backup", fixture{
			text:    selection,
			backups: fault,
		}, "unknown", rollbackUnknown, "read save sweep backups"},
		{"absent", fixture{}, "done", "", "read sweep backups"},
		{"both", fixture{text: selection + block}, "done", "", "read save sweep backups"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := tc.file
			got, err := New(&file).Rollback(t.Context(), RollbackCommand{})
			if err != nil || got.Status != tc.status || got.Code != tc.code || file.events != tc.events || file.saved != "" {
				t.Errorf("%+v %v, %q, wrote %q", got, err, file.events, file.saved)
			}
			if got.Status != "done" && (got.Block || got.Selection) {
				t.Fatal("uncertain evidence")
			}
		})
	}
}

func TestNoRepeat(t *testing.T) {
	f := &fixture{}
	s := New(f)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, _ := s.Rollback(ctx, RollbackCommand{})
	if got.Status != "refused" || f.events != "" {
		t.Fatal(got)
	}
	s.busy <- struct{}{}
	got, _ = s.Rollback(t.Context(), RollbackCommand{})
	if got.Status != "refused" || f.events != "" {
		t.Fatal(got)
	}
}
