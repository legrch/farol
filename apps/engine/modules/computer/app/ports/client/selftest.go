package client

import (
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/mutation"
)

// SelfTestScratch is the ordinary owner engine's answer for one scratch: its
// operation, workspace and generation, phase and publication, whether it has a
// receipt with the receipt's directory, its binding, and the code of its
// recorded failure, empty when it has none.
type SelfTestScratch struct {
	OperationID, WorkspaceID string
	ComputerGeneration       uint64
	Phase, Publication       string
	Receipt                  bool
	Directory                mutation.DirectoryIdentity
	Scratch                  mutation.ScratchBinding
	FailureCode              string
}

// SelfTestRemoval is the ordinary owner engine's answer for one removal of a
// scratch.
type SelfTestRemoval struct{ Phase, Publication, FailureCode string }

// SelfTestCommand is the command of one shell check: its operation, connector
// call and cancellation, and its input.
type SelfTestCommand struct {
	OperationID, CallID, CancelOperationID string
	Input                                  ShellInput
}

// SelfTestOutcome is the durable outcome of one self-test effect on a
// scratch fixture: its operation, phase, publication and path, whether it
// has a receipt with the receipt's kind and after digest, and the code of
// its recorded failure, empty when it has none.
type SelfTestOutcome struct {
	OperationID, Phase, Publication string
	RelativePath                    string
	Receipt                         bool
	ReceiptKind                     string
	AfterSHA256                     string
	FailureCode                     string
}

// SelfTestFileInput is the one connector write or edit of a self-test
// fixture file: a write of Content, or an edit of OldText to NewText from
// the file whose digest is ExpectedSHA256.
type SelfTestFileInput struct {
	WorkspaceID, RelativePath string
	Edit                      bool
	Content                   string
	ExpectedSHA256            string
	OldText, NewText          string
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

// SelfTestCheckKind is the workspace call one self-test check makes.
type SelfTestCheckKind string

// The workspace calls a self-test check makes.
const (
	SelfTestCatalogue SelfTestCheckKind = "catalogue"
	SelfTestBootstrap SelfTestCheckKind = "bootstrap"
	SelfTestList      SelfTestCheckKind = "list"
	SelfTestSearch    SelfTestCheckKind = "search"
	SelfTestRead      SelfTestCheckKind = "read"
)

// SelfTestCheckInput is one self-test workspace check: its call, its
// connector call ID, the checked workspace and path, a search's pattern,
// the code a catalogue reports when the workspace is listed without a
// refusal, and the run's fixture custody it borrows.
type SelfTestCheckInput struct {
	Kind                              SelfTestCheckKind
	CallID, WorkspaceID, RelativePath string
	Pattern, Mismatch                 string
	Binding                           store.ScratchReadBinding
}

// SelfTestProcessState is a self-test shell check process's state.
type SelfTestProcessState string

// SelfTestSupervisorState is the state of a check process's supervisor.
type SelfTestSupervisorState string

// SelfTestRootState is the state of a check process's root.
type SelfTestRootState string

// SelfTestCleanup is the state of a check process group's or its
// descendants' cleanup.
type SelfTestCleanup string

// SelfTestCancelStatus is a check process cancellation's acknowledgement.
type SelfTestCancelStatus string

// SelfTestShellStarted is a started check process's handle.
type SelfTestShellStarted struct{ Handle string }

// SelfTestShellRead is one read of a check process from offset zero of each
// stream: exactly the facts a shell check classifies.
type SelfTestShellRead struct {
	Handle                                                                       string
	State                                                                        SelfTestProcessState
	RootState                                                                    SelfTestRootState
	Supervisor                                                                   SelfTestSupervisorState
	RootWaited                                                                   bool
	ExitCode                                                                     *int
	ExitSignal                                                                   int
	GroupCleanup, DescendantCleanup                                              SelfTestCleanup
	StdoutBase64, StderrBase64                                                   string
	StdoutOffset, StderrOffset, StdoutNext, StderrNext, StdoutBytes, StderrBytes uint64
	OutputLimitReached, OutputDrained, CancelRequested, TimedOut, AuthorityLost  bool
}

// SelfTestShellCancelled is a check process cancellation's acknowledgement.
type SelfTestShellCancelled struct{ Status SelfTestCancelStatus }
