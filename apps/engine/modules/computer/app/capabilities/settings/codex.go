package settings

import (
	"context"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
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

// codeUnconfigured answers a check of the saved Codex where none is saved.
const codeUnconfigured = "CODEX_HOST_NOT_CONFIGURED"

// Check is the check of a Codex as the owner of the authority has it made, and
// what the settings then make of it. It runs the program without a turn, a lock or
// the authority: whatever changes meanwhile is seen as its result is saved.
func (s *Capability) Check(ctx context.Context, choice settings.CodexChoice) (capabilityport.CodexChecked, error) {
	pick := settings.CodexPick{
		Path:     choice.Path,
		Expected: choice.Expected,
	}
	saved, read := s.chosen(ctx)
	if !read {
		return capabilityport.CodexChecked{Refused: codeReadFailed}, nil
	}
	if pick.Path == "" {
		if saved == nil || saved.Path == "" {
			return capabilityport.CodexChecked{Refused: codeUnconfigured}, nil
		}
		pick.Path = saved.Path
	}
	begun := s.deps.Now()
	found, refused, err := s.examine(ctx, pick)
	took := s.deps.Now().Sub(begun)
	if ctx.Err() != nil {
		return capabilityport.CodexChecked{}, ctx.Err()
	}
	out := capabilityport.CodexChecked{Report: func(ctx context.Context) {
		if refused != nil && s.deps.Refusals != nil {
			s.deps.Refusals.Write(ctx, audit.CodexRefusal(refused.Proof, refused.Code, took))
		}
	}}
	var host settings.Host
	if err == nil {
		host, err = settings.HostOf(found, s.deps.BuildID)
	}
	if err != nil {
		failed := settings.FailureOf(err)
		out.Failed = failed.Code
		if failed.Code == domain.CodexStale {
			return out, ctx.Err()
		}
		canonical := ""
		if s.deps.CodexFiles != nil {
			look, done := s.deps.Deadlines.WithTimeout(ctx, lookLimit)
			canonical = s.deps.CodexFiles.Canonical(look, pick.Path)
			done()
		}
		rule := settings.OfSavedHost(pick.Path, canonical, settings.RecordedOf(failed))
		if choice.Path == "" {
			rule = settings.StillOf(saved, rule)
		} else {
			// A pick that failed says nothing about what was chosen after it.
			rule = settings.WhileOf(saved, rule)
		}
		out.Unchanged = func(ctx context.Context) bool { return s.leaves(ctx, rule) }
		change := request.Change{
			Rule:          rule,
			SkipUnchanged: true,
			Host:          true,
		}
		out.Apply, out.Announce = s.applying(change, stated{}), s.announcing(change)
		return out, ctx.Err()
	}
	out.Found = &found
	host.SelectedPath = pick.Path
	// Looked at only for a Codex without a proven handoff: a volume that hangs may
	// not hold a proven one back.
	if !found.Handoff.Supported() {
		host.MissingPath = s.missing(ctx)
	}
	rule := settings.StillOf(saved, settings.RecordHost(host, stamp(s.deps.Now())))
	change := request.Change{
		Rule: rule,
		Host: true,
	}
	out.Apply = s.applying(change, stated{
		saved:  host.Replaces,
		beside: s.beside(&found.Controls),
	})
	out.Announce = s.announcing(change)
	return out, ctx.Err()
}

// applying makes one change of a check and answers it as its owner is told.
func (s *Capability) applying(change request.Change, also stated) func(context.Context) (connector.Recorded, error) {
	return func(ctx context.Context) (connector.Recorded, error) {
		return s.change(ctx, change, also).recorded(), nil
	}
}

// announcing announces what was decided, once it is admitted.
func (s *Capability) announcing(change request.Change) func(context.Context) (unmade func(refused bool) (code string)) {
	return func(ctx context.Context) func(bool) string { return s.Announce(ctx, change) }
}

// examine has the pick checked within its bound. Where that or ctx ends first the
// check is given up, and its program with it.
func (s *Capability) examine(ctx context.Context, pick settings.CodexPick) (settings.Checked, *settings.SchemaRefusal, error) {
	if s.deps.Codex == nil {
		return settings.Checked{}, nil, &domain.CodexFailure{Code: domain.CodexFailed}
	}
	bounded, done := s.deps.Deadlines.WithTimeout(ctx, choiceLimit)
	defer done()
	var found settings.Checked
	var refused *settings.SchemaRefusal
	var err error
	over := make(chan struct{})
	go func() {
		defer close(over)
		checked, failure := s.deps.Codex.Check(bounded, pick)
		err = failure
		if checked != nil {
			found, refused = checked.Found, checked.Refused
		}
	}()
	select {
	case <-over:
		return found, refused, err
	case <-bounded.Done():
	}
	// Nothing ends the reading of a file on a volume that hangs. What it comes to
	// is read by nobody, and nothing runs after it.
	ending, ended := s.deps.Deadlines.WithTimeout(context.WithoutCancel(ctx), endLimit)
	defer ended()
	select {
	case <-over:
	case <-ending.Done():
	}
	return settings.Checked{}, nil, &domain.CodexFailure{Code: domain.CodexFailed}
}

// missing is the path of the saved Codex where no file is at it any more.
func (s *Capability) missing(ctx context.Context) string {
	saved := settings.SavedCodexOf(s.Current(ctx)).Path
	if saved == "" || s.deps.CodexFiles == nil {
		return ""
	}
	look, done := s.deps.Deadlines.WithTimeout(ctx, lookLimit)
	defer done()
	if !s.deps.CodexFiles.Missing(look, saved) {
		return ""
	}
	return saved
}

// chosen is the saved Codex as a check begins, nil where no document is known. It is
// false where a write was never read back and the file still cannot be read: what is
// shown then may be a Codex that the owner replaced or removed.
func (s *Capability) chosen(ctx context.Context) (*settings.SavedCodex, bool) {
	shown := s.Snapshot(ctx)
	if shown.Unread {
		leave := s.enter(ctx)
		if leave == nil {
			return nil, false
		}
		read := s.readable(ctx)
		leave()
		if !read {
			return nil, false
		}
		shown = s.Snapshot(ctx)
	}
	if shown.Document == nil {
		return nil, true
	}
	saved := settings.SavedCodexOf(shown.Document)
	return &saved, true
}

// leaves reports a change that leaves the shown document as it is. Where the file
// may hold another one nobody can say so.
func (s *Capability) leaves(ctx context.Context, decided settings.Change) bool {
	shown := s.Snapshot(ctx)
	if shown.Document == nil || shown.Unread {
		return false
	}
	return settings.Leaves(shown.Document, decided)
}
