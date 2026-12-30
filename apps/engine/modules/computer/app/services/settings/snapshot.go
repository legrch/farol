package settings

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings/access"
)

// SnapshotQuery asks for the document.
type SnapshotQuery struct{}

// SnapshotResult is the document, or why it cannot be shown.
type SnapshotResult struct {
	Document *document.Object
	Steps    settings.Steps
	Folders  access.FolderSet
	Error    string
	Held     string
	// Withheld says that the document grants what a refused write was to take
	// away, so that it is not published until that is settled.
	Withheld bool
	Stays    *AccessStays
	// Unread says that the file may hold another document than this one: a write
	// was sent and never read back.
	Unread   bool
	Sequence uint64
	Served   settings.Served
}

// Snapshot answers the current document without waiting for a turn.
func (s *Service) Snapshot(context.Context, SnapshotQuery) (*SnapshotResult, error) {
	s.mu.lock()
	defer s.mu.unlock()
	return s.shown(), nil
}

// BindShell supplies this launch's diagnostic before the first desktop read.
// It changes neither the saved consent nor the permissions of any slot.
func BindShell(s *Service, reason process.NativeRefusalReason, log func(...any)) {
	if reason == "" {
		return
	}
	s.mu.lock()
	defer s.mu.unlock()
	s.shellRefusal = process.ParseNativeRefusalReason(string(reason))
	s.logShell = log
	s.tellShell()
}

// Under mu, report once, including when Commands first turn on after startup.
func (s *Service) tellShell() {
	if s.logShell != nil && s.held != nil && s.held.Text("computer.commands") == "workspace" {
		s.logShell("farol backend: commands unavailable", s.shellRefusal)
		s.logShell = nil
	}
}

// shown is the current document under the floor, or why there is none, with
// its place in the order of shown states. The caller holds mu.
func (s *Service) shown() *SnapshotResult {
	if s.held == nil {
		return &SnapshotResult{Error: s.fault, Held: s.holding, Withheld: s.withheld, Sequence: s.sequence, Served: s.served}
	}
	doc := settings.Floored(s.held, s.floor)
	folders := access.Describe(doc)
	if doc.Text("computer.commands") == "workspace" {
		folders.ShellRefusal = string(s.shellRefusal)
	}
	return &SnapshotResult{Document: doc, Steps: settings.Assess(doc, s.deps.BuildID), Folders: folders, Held: s.holding, Withheld: s.withheld, Stays: s.stays, Unread: s.unread, Sequence: s.sequence, Served: s.served}
}
