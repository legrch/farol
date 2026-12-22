package update

// EffectKind names one port of the installed updater.
type EffectKind string

const (
	Publish             EffectKind = "publish"
	CancelPending       EffectKind = "cancelPending"
	RecoverRetained     EffectKind = "recover"
	Discover            EffectKind = "discover"
	Transfer            EffectKind = "download"
	Import              EffectKind = "prepareLocal"
	Retain              EffectKind = "retain"
	SkipBuild           EffectKind = "skip"
	DeferBuild          EffectKind = "defer"
	Apply               EffectKind = "restart"
	ApplyQuitting       EffectKind = "applyOnQuit"
	RestorePrevious     EffectKind = "restore"
	DescribeNotice      EffectKind = "notice"
	MarkSeen            EffectKind = "noticeSeen"
	ResolveFailure      EffectKind = "noticeFailureResolved"
	ReadAutomatic       EffectKind = "readAutomaticUpdatePreference"
	WriteAutomatic      EffectKind = "writeAutomaticUpdatePreference"
	ReadQuitPreference  EffectKind = "readInstallOnQuitPreference"
	WriteQuitPreference EffectKind = "writeInstallOnQuitPreference"
)

// Effect is one port call with its arguments. ID is nonzero when the machine
// waits for the Reply; a zero ID is performed and its result is ignored.
type Effect struct {
	ID         uint64
	Kind       EffectKind
	View       View    // Publish, DescribeNotice
	Package    Package // Retain, Apply, ApplyQuitting
	BuildID    string  // SkipBuild, DeferBuild
	Action     Action  // RestorePrevious
	Key        string  // MarkSeen
	Versioned  bool    // DescribeNotice: a version was shown before
	Version    string  // DescribeNotice
	Reuse      bool    // DescribeNotice: the previous failure's key may be reused
	Enabled    bool    // WriteAutomatic, WriteQuitPreference
	Scope      Scope   // WriteAutomatic
	Confirmed  string  // Apply: the version whose browser interruption was confirmed
	DeadlineAt int64   // ApplyQuitting: no relaunch and no Quit request
}

// Completion is a command that ended. Failed means the caller sees an error:
// the clock was unreadable, a last publication failed, or Close could not
// confirm an abandoned write. Result fields are zero unless the command has them.
type Completion struct {
	Call    uint64
	Command CommandKind
	Failed  bool
	Code    string
	Receipt Receipt    // ApplyOnQuit
	Written Preference // SetAutomatic, SetOnQuit
}

// Rejection says why an input changed nothing.
type Rejection uint8

const (
	Applied Rejection = iota
	// NotOutstanding is an answer or report for an effect that is not waited
	// for: never issued, already answered, or issued without an ID.
	NotOutstanding
	// Mismatched is an answer of a kind the effect cannot give.
	Mismatched
	// Unsupported is an input of no known kind.
	Unsupported
)

// Output is what one input produced. Effects are performed in order.
type Output struct {
	Effects   []Effect
	Completed []Completion
	Rejection Rejection
	// Withdrawn says that the effect of a Leaving must not be performed. It is
	// no longer outstanding.
	Withdrawn bool
}
