package update

// Clock is one reading of the host clock. The zero value is a failed read.
type Clock struct {
	Milliseconds int64
	Read         bool
}

// Input is a Command, a Reply to an effect, a transfer Report or a Leaving.
type Input interface{ input() }

type CommandKind string

const (
	Initialize     CommandKind = "initialize"
	Check          CommandKind = "check"
	ManualCheck    CommandKind = "manualCheck"
	ScheduledCheck CommandKind = "scheduledCheck"
	Download       CommandKind = "download"
	Skip           CommandKind = "skip"
	Later          CommandKind = "later"
	Restart        CommandKind = "restart"
	ConfirmRestart CommandKind = "restartConfirmed"
	PrepareLocal   CommandKind = "prepareLocal"
	Close          CommandKind = "close"
	ApplyOnQuit    CommandKind = "applyOnNormalQuit"
	Acknowledge    CommandKind = "acknowledgeNotice"
	SetAutomatic   CommandKind = "setAutomaticUpdatePreference"
	SetOnQuit      CommandKind = "setInstallOnQuitPreference"
)

type Scope string

const (
	DownloadAndInstall Scope = "download-and-install"
	OnNormalQuit       Scope = "install-on-normal-quit"
)

// Eligibility is what the host answered, before the Quit command was made, to
// whether an install on normal Quit leaves the application usable. The zero
// value is an unconfirmed answer.
type Eligibility uint8

const (
	Unconfirmed Eligibility = iota
	Eligible
	RequiresRelaunch
)

const OrdinaryQuit = "ordinary-quit"

type QuitRequest struct {
	Kind       string
	DeadlineAt int64
}

// Command carries the arguments of its kind only. Call is the caller's own
// nonzero token; the completion of the command echoes it.
type Command struct {
	Call        uint64
	Kind        CommandKind
	Manual      bool        // Check
	Version     string      // ConfirmRestart
	Replacing   bool        // PrepareLocal
	BuildID     string      // PrepareLocal when Replacing
	Key         string      // Acknowledge
	Offer       string      // Download, Skip and Later from the displayed view
	Enabled     bool        // SetAutomatic, SetOnQuit
	Scope       Scope       // SetAutomatic
	Request     QuitRequest // ApplyOnQuit
	Eligibility Eligibility // ApplyOnQuit
}

// Reply answers one outstanding effect.
type Reply struct {
	Effect uint64
	Answer Answer
}

type Stage string

const (
	Transferring Stage = "transferring"
	Verifying    Stage = "verifying"
)

// Progress is observational: transferred bytes never establish a package.
type Progress struct {
	Stage         Stage
	ReceivedBytes int64
	TotalBytes    int64
}

// Report is progress of an outstanding download effect.
type Report struct {
	Effect   uint64
	Progress Progress
}

// Leaving asks, as the owner is about to hand an effect to its performer,
// whether it may still go. Output.Withdrawn says that it may not.
type Leaving struct{ Effect uint64 }

func (Command) input() {}
func (Reply) input()   {}
func (Report) input()  {}
func (Leaving) input() {}

// Answer is a closed set; each effect kind accepts some of it.
type Answer interface{ answer() }

// Done is success without a value.
type Done struct{}

// Lost is an effect that failed without a classified result. It may have
// happened.
type Lost struct{}

// Expired is an operation the owner stopped waiting for: a notice operation
// that outlived its bound, or a notice operation or preference write whose
// performer is gone. It was abandoned, not cancelled, so it may still land.
type Expired struct{}

// Requirement is what a refusal said about recovery; most ports may say nothing.
type Requirement uint8

const (
	Unstated Requirement = iota
	Required
	NotRequired
)

// Refused is a classified failure. RetryAt is the clock from which a refused
// search or download may be asked again, zero when the refusal names none.
type Refused struct {
	Code     string
	Recovery Requirement
	RetryAt  int64
}

// Package is a reference to bytes the installed release owner verified. It is
// not authority to install.
type Package struct {
	Handle         string
	Version        string
	BuildID        string
	ArchiveSHA256  string
	ArtifactSHA256 string
	Notes          string
}

// Restored is what startup recovery found. BlockedBy says why the package is still
// here though a restart was asked for.
type Restored struct {
	Retained  bool
	Package   Package
	BlockedBy string
}

// Choices is what the owner chose about releases, as it is kept. The zero value
// is a record that could not be read.
type Choices struct {
	Read            bool
	SkippedVersion  string
	DeferredVersion string
}

// Found is what discovery found, with the facts that decide who sees it.
type Found struct {
	Available bool
	Version   string
	BuildID   string
	Notes     string
	// DeclinedBuildID is the build whose installation ended without success.
	DeclinedBuildID string
	Choices         Choices
}

// Staged is a downloaded or imported package that is not yet retained.
type Staged struct{ Package Package }

type HandoffStatus string

const (
	Accepted HandoffStatus = "accepted"
	Blocked  HandoffStatus = "blocked"
	Unknown  HandoffStatus = "unknown"
)

// Handoff answers restart and apply on Quit. Any other status, and a
// refusal without a code, is not understood. Apply on Quit also refuses a
// malformed code, and an accepted answer that carries one.
type Handoff struct {
	Status HandoffStatus
	Code   string
}

// Notice is the presentation key of the current view.
type Notice struct {
	Key       string
	Seen      bool
	BlockedBy string
}

type PreferenceStatus string

const (
	Confirmed         PreferenceStatus = "confirmed"
	PreferenceBlocked PreferenceStatus = "blocked"
	PreferenceUnknown PreferenceStatus = "unknown"
	PreferenceRefused PreferenceStatus = "refused"
)

// Preference is a persisted choice, or the outcome of writing one. It is not
// proof that any release effect ran.
type Preference struct {
	Status  PreferenceStatus
	Enabled bool
	Scope   Scope
	Code    string
}

func (Done) answer()       {}
func (Lost) answer()       {}
func (Expired) answer()    {}
func (Refused) answer()    {}
func (Restored) answer()   {}
func (Found) answer()      {}
func (Staged) answer()     {}
func (Handoff) answer()    {}
func (Notice) answer()     {}
func (Preference) answer() {}

// accepts is the table of answers each effect can give. Every effect can be
// lost.
func accepts(kind EffectKind, answer Answer) bool {
	switch answer.(type) {
	case Lost:
		return true
	case Done:
		return kind == Publish || kind == Retain || kind == SkipBuild || kind == DeferBuild || kind == MarkSeen || kind == ResolveFailure
	case Refused:
		return kind == RecoverRetained || kind == Discover || kind == Transfer || kind == Import || kind == Retain ||
			kind == SkipBuild || kind == DeferBuild || kind == MarkSeen || kind == ResolveFailure
	case Expired:
		return kind == DescribeNotice || kind == MarkSeen || kind == ResolveFailure ||
			kind == WriteAutomatic || kind == WriteQuitPreference
	case Restored:
		return kind == RecoverRetained
	case Found:
		return kind == Discover
	case Staged:
		return kind == Transfer || kind == Import
	case Handoff:
		return kind == Apply || kind == ApplyQuitting
	case Notice:
		return kind == DescribeNotice
	case Preference:
		return kind == ReadAutomatic || kind == WriteAutomatic || kind == ReadQuitPreference || kind == WriteQuitPreference
	default:
		return false
	}
}
