package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// mark records that what is shown changed. The caller holds mu.
func (s *Capability) mark() {
	if s.authority != nil {
		s.served = s.authority.Served()
	}
	s.sequence++
	close(s.changed)
	s.changed = make(chan struct{})
}

// current is the saved document, without the floor.
func (s *Capability) current() *document.Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.held
}

// inFile is the document as the file has it, nil where nobody can say.
func (s *Capability) inFile() *document.Object {
	if s.unread {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.fenced || s.held == nil {
		return nil
	}
	return s.saved
}

func (s *Capability) floored(d *document.Object) *document.Object {
	s.mu.Lock()
	defer s.mu.Unlock()
	return settings.Floored(d, s.floor)
}

func (s *Capability) lost() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.fenced
}

// adopt takes exactly this document as the current one. false says the writer
// was marked lost meanwhile and keeps none: the mark and the adoption are one.
func (s *Capability) adopt(d *document.Object) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.take(d, d)
}

// take has held as the current document, over the one the file has, for a caller
// that holds mu.
func (s *Capability) take(held, saved *document.Object) bool {
	if s.fenced {
		return false
	}
	s.held, s.saved, s.fault = held, saved, ""
	s.unread = false
	s.mark()
	return true
}

// reread adopts a document read again after a write, as a load reads it: what
// a load withdraws is withdrawn, under the floor, and nothing is migrated or
// written. The turn protects the floor through adoption. An unread file
// leaves the fallback document visible with Claude access paused.
func (s *Capability) reread(ctx context.Context, d, saved *document.Object, unread bool) bool {
	s.mu.Lock()
	held := s.invalidated(d)
	s.mu.Unlock()
	candidate := held
	if unread {
		candidate = nil
	}
	s.pauseClaude(ctx, candidate)
	s.mu.Lock()
	defer s.mu.Unlock()
	taken := s.take(held, saved)
	s.unread = taken && unread
	return taken
}

// invalidated is the document without what settings of an older build may not
// grant, under the floor that keeps it so. The caller holds mu.
func (s *Capability) invalidated(d *document.Object) *document.Object {
	if !s.fenced && settings.Withdrawable(d) {
		without := settings.Withdrawn(d)
		s.floor = settings.Floor(d, without, s.floor)
		d = without
	}
	return settings.Floored(d, s.floor)
}

// readable says the held document may be judged, served and saved over. After a
// write that was never read back the file is read once more; the change itself
// is never sent again. The caller holds the turn.
func (s *Capability) readable(ctx context.Context) bool {
	// A lost writer holds no document, and every caller refuses that itself.
	return !s.unread || s.lost() || s.reloadDocument(ctx)
}

// reloadDocument reads the file as it now stands and adopts it, false where it cannot.
// The caller holds the turn.
func (s *Capability) reloadDocument(ctx context.Context) bool {
	saved, err := s.deps.Documents.LoadDocument()
	if err != nil || saved == nil {
		return false
	}
	return s.reread(ctx, saved, saved, false)
}

// fenceDocument records a write whose outcome is unknown. It takes no turn: a fence
// marks the loss while a write is still under way.
func (s *Capability) fenceDocument() {
	s.mu.Lock()
	s.fenced, s.held, s.fault = true, nil, codeReadFailed
	s.mark()
	s.mu.Unlock()
	s.deps.Documents.FenceDocument()
}

// unmoved refuses a document that is no longer the current one, or a fenced
// writer.
func (s *Capability) unmoved(expected *document.Object) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held != expected || s.fenced {
		return errFenced
	}
	return nil
}
