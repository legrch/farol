package authority

// Change is one change of the settings that a command of the authority
// applies, as it was asked for: its kind, the clock, the revision it was decided
// over where that matters, and its raw input. The guide binds its steps to
// the computer generation independently of unrelated settings revisions.
type Change struct {
	Kind              string
	Now               string
	Revision          *uint64
	Generation        *uint64
	CommandGeneration *uint64
	ReduceOnly        bool
	Input             []byte
}

// Addition approves the pending pick of SelectionID or, without one, what
// the desktop picked just now.
type Addition struct {
	SelectionID string
	Picked      *Picked
	Access      Access
}

// Picked is what the native folder picker answered and what was measured
// then.
type Picked struct {
	Answer   string
	Root     string
	Label    string
	Identity RootIdentity
}

// Verification is the owner's verification of one folder. A Revision
// narrows it to exactly that document and Generation to one computer approval.
// Confirms makes it Farol's own check, as
// in ResumeVerification.
type Verification struct {
	WorkspaceID string
	CheckID     string
	Runtime     string
	Revision    *uint64
	Generation  *uint64
	Confirms    *RootIdentity
}
