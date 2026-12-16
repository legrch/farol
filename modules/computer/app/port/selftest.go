package port

// SelfTestCode is one code a self-test effect's failure carries, with its
// retry disposition.
type SelfTestCode struct{ Code, Retry string }

// SelfTestFailure is one self-test effect's error, classified at its bridge:
// whether it is an unsettled connector mutation, and the mutation and
// workspace failures it carries, each nil when it carries none. The
// self-test service decides what each means for its step.
type SelfTestFailure struct {
	Unsettled           bool
	Mutation, Workspace *SelfTestCode
}

func (f *SelfTestFailure) Error() string {
	switch {
	case f == nil:
		return "self-test effect failed"
	case f.Unsettled:
		return "self-test effect unsettled"
	case f.Mutation != nil:
		return f.Mutation.Code
	case f.Workspace != nil:
		return f.Workspace.Code
	}
	return "self-test effect failed"
}

// SelfTestOutcome is the durable outcome of one self-test effect on a
// scratch fixture: its operation, phase and publication, whether it has a
// receipt and the receipt's after digest, and the code of its recorded
// failure, empty when it has none.
type SelfTestOutcome struct {
	OperationID, Phase, Publication string
	Receipt                         bool
	AfterSHA256                     string
	FailureCode                     string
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

// SelfTestCheckRequest is one self-test workspace check: its call, its
// connector call ID, the checked workspace and path, a search's pattern,
// the code a catalogue reports when the workspace is listed without a
// refusal, and the run's fixture custody it borrows.
type SelfTestCheckRequest struct {
	Kind                              SelfTestCheckKind
	CallID, WorkspaceID, RelativePath string
	Pattern, Mismatch                 string
	Binding                           ScratchReadBinding
}
