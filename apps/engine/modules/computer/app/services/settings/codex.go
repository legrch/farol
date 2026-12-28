package settings

import (
	"context"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

const (
	// choiceLimit bounds the check that a command of the owner asks for, with the
	// reading of the file.
	choiceLimit = 30 * time.Second
	// endLimit is how long the end of a check that was given up is waited for: its
	// program has a grace of its own. A file that hangs is waited for no longer.
	endLimit = 4 * time.Second
	// lookLimit bounds a look at where a path leads.
	lookLimit = 2 * time.Second
)

// Codexes is the check of a Codex as the owner of the authority has it made, and
// what the settings then make of it.
type Codexes struct{ Settings *Service }

var _ capability.AuthorityCodex = Codexes{}

// Check runs the program without a turn, a lock or the authority: whatever changes
// meanwhile is seen as its result is saved.
func (c Codexes) Check(ctx context.Context, choice capability.CodexChoice) (capability.CodexChecked, error) {
	s := c.Settings
	pick := settings.CodexPick{Path: choice.Path, Expected: choice.Expected}
	var saved settings.SavedCodex
	var number uint64
	if pick.Path == "" {
		if saved = settings.SavedCodexOf(presented(ctx, s)); saved.Path == "" {
			return capability.CodexChecked{Unconfigured: true}, nil
		}
		pick.Path = saved.Path
	} else {
		number = s.chooses()
	}
	// said makes the change of a check that says something: of a pick unless a later
	// one took its place, and of the saved Codex only while it is the saved one.
	said := func(change settings.Change, late func(*document.Object) (*document.Object, error)) settings.Change {
		if number == 0 {
			return settings.StillOf(saved, change)
		}
		return func(d *document.Object) (*document.Object, error) {
			if s.overtaken(number) {
				return late(d)
			}
			return change(d)
		}
	}
	begun := s.deps.Now()
	found, refused, err := s.examine(ctx, pick)
	took := s.deps.Now().Sub(begun)
	if ctx.Err() != nil {
		return capability.CodexChecked{}, ctx.Err()
	}
	out := capability.CodexChecked{Report: func(ctx context.Context) {
		if refused != nil && s.deps.Refusals != nil {
			s.deps.Refusals.Refused(ctx, *refused, took)
		}
	}}
	var host settings.Host
	if err == nil {
		host, err = settings.HostOf(found, s.deps.BuildID)
	}
	if err != nil {
		failed := settings.FailureOf(err)
		out.Failed = failed.Code
		if failed.Code == settings.CodexStale {
			return out, ctx.Err()
		}
		canonical := ""
		if s.deps.CodexFiles != nil {
			look, done := s.deps.WithTimeout(ctx, lookLimit)
			canonical = s.deps.CodexFiles.Canonical(look, pick.Path)
			done()
		}
		// An overtaken failure says nothing about what was chosen after it.
		rule := said(settings.OfSavedHost(pick.Path, canonical, failed.Recorded()),
			func(d *document.Object) (*document.Object, error) { return d, nil })
		out.Unchanged = func(ctx context.Context) bool { return s.leaves(ctx, rule) }
		out.Apply, out.Announce = s.applying(ChangeCommand{Rule: rule, SkipUnchanged: true, Host: true}), s.announcing(rule)
		return out, ctx.Err()
	}
	out.Found = &found
	host.SelectedPath = pick.Path
	// Looked at only for a Codex without a proven handoff: a volume that hangs may
	// not hold a proven one back.
	if !found.Handoff.Supported() {
		host.MissingPath = s.missing(ctx)
	}
	rule := said(settings.RecordHost(host, stamp(s.deps.Now())),
		func(*document.Object) (*document.Object, error) { return nil, settings.AuthorityMoved })
	apply := s.applying(ChangeCommand{Rule: rule, Saved: host.Replaces, Host: true, Beside: s.beside(&found.Controls)})
	out.Apply = func(ctx context.Context) (capability.Recorded, error) {
		recorded, err := apply(ctx)
		if err == nil && recorded.Status != capability.RecordRefused {
			s.chose(number)
		}
		return recorded, err
	}
	out.Announce = s.announcing(rule)
	return out, ctx.Err()
}

// examine has the pick checked within its bound. Where that or ctx ends first the
// check is given up, and its program with it.
func (s *Service) examine(ctx context.Context, pick settings.CodexPick) (settings.Checked, *settings.SchemaRefusal, error) {
	if s.deps.Codex == nil {
		return settings.Checked{}, nil, &settings.CodexFailure{Code: settings.CodexFailed}
	}
	bounded, done := s.deps.WithTimeout(ctx, choiceLimit)
	defer done()
	var found settings.Checked
	var refused *settings.SchemaRefusal
	var err error
	over := make(chan struct{})
	go func() {
		defer close(over)
		found, refused, err = s.deps.Codex.Check(bounded, pick)
	}()
	select {
	case <-over:
		return found, refused, err
	case <-bounded.Done():
	}
	// Nothing ends the reading of a file on a volume that hangs. What it comes to
	// is read by nobody, and nothing runs after it.
	ending, ended := s.deps.WithTimeout(context.WithoutCancel(ctx), endLimit)
	defer ended()
	select {
	case <-over:
	case <-ending.Done():
	}
	return settings.Checked{}, nil, &settings.CodexFailure{Code: settings.CodexFailed}
}

// missing is the path of the saved Codex where no file is at it any more.
func (s *Service) missing(ctx context.Context) string {
	saved := settings.SavedCodexOf(presented(ctx, s)).Path
	if saved == "" || s.deps.CodexFiles == nil {
		return ""
	}
	look, done := s.deps.WithTimeout(ctx, lookLimit)
	defer done()
	if !s.deps.CodexFiles.Missing(look, saved) {
		return ""
	}
	return saved
}

// picking orders the picks of the owner, read and written under mu: the last one
// that began and the last one that was saved.
type picking struct{ begun, saved uint64 }

// chooses numbers a pick that begins.
func (s *Service) chooses() uint64 {
	s.mu.lock()
	defer s.mu.unlock()
	s.picks.begun++
	return s.picks.begun
}

// chose counts a pick that may be saved. A check of the saved Codex is none.
func (s *Service) chose(number uint64) {
	s.mu.lock()
	defer s.mu.unlock()
	s.picks.saved = max(s.picks.saved, number)
}

// overtaken reports that the owner picked another one later, which was saved first.
func (s *Service) overtaken(number uint64) bool {
	s.mu.lock()
	defer s.mu.unlock()
	return number < s.picks.saved
}
