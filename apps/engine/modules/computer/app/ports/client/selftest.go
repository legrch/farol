package client

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/selftest"
)

// SelfTestCommand is the command of one shell check: its operation, connector
// call and cancellation, and its input.
type SelfTestCommand struct {
	OperationID, CallID, CancelOperationID string
	Input                                  process.ShellInput
}

// SelfTestMatch is one search match a self-test workspace check observed.
type SelfTestMatch struct {
	Path      string
	Line      uint64
	Text      string
	Truncated bool
}

// SelfTestCheck is the content-free facts of one self-test workspace check:
// the read's text, size, digest and paging; the catalogue's match of the
// checked workspace and its code; the bootstrap's completion and scope; the
// list's truncation and entries; the search's limits and matches.
type SelfTestCheck struct {
	Text                       string
	Bytes                      uint64
	SHA256                     string
	Paged                      bool
	Match                      bool
	MatchCode                  string
	Complete                   bool
	WorkspaceID                string
	RelativeDirectory          string
	Truncated                  bool
	Entries                    []string
	ResultLimited, ScanLimited bool
	Matches                    []SelfTestMatch
}

// SelfTestCheckInput is one self-test workspace check: its call, its
// connector call ID, the checked workspace and path, a search's pattern,
// the code a catalogue reports when the workspace is listed without a
// refusal, and the run's fixture custody it borrows.
type SelfTestCheckInput struct {
	Kind                              selftest.CheckKind
	CallID, WorkspaceID, RelativePath string
	Pattern, Mismatch                 string
	Binding                           store.ScratchReadBinding
}
