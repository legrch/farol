package update

type Phase string

const (
	Idle        Phase = "idle"
	Recovery    Phase = "recovery"
	Checking    Phase = "checking"
	Downloading Phase = "downloading"
	Available   Phase = "available"
	Ready       Phase = "ready"
	Applying    Phase = "applying"
	Failed      Phase = "failed"
)

// View is the public view. It holds values only, so a copy shares nothing. An
// empty string, a false presence flag and a zero struct are absent fields.
type View struct {
	Phase            Phase
	Checked          bool // Idle: CheckedAt is set
	CheckedAt        int64
	Version          string
	Deferred         bool
	BlockedBy        string
	Code             string
	RecoveryRequired bool
	RollbackVersion  string
	Notes            string
	Noticed          bool
	Notice           Notice
	Progress         Progress
	Automatic        Preference // present when the lifetime reads it
	OnQuit           Preference // present when the lifetime reads it
}

// View returns the public view with the preferences this lifetime reads.
func (s State) View() View {
	view := s.view
	if s.ports.ReadAutomatic {
		view.Automatic = s.automatic
	}
	if s.ports.ReadOnQuit {
		view.OnQuit = s.onQuit
	}
	return view
}

// AutomaticPreference is the held choice, also when no port reads it.
func (s State) AutomaticPreference() Preference { return s.automatic }

// OnQuitPreference is the held choice, also when no port reads it.
func (s State) OnQuitPreference() Preference { return s.onQuit }

// HandoffSafe reports whether the renderer owner may change: every
// updater-owned effect is quiet and nothing is unconfirmed.
func (s State) HandoffSafe() bool {
	view := s.view
	quiet := s.initialized && !s.closed && s.quit.Status == QuitIdle && !s.lane.busy && !s.scheduled &&
		s.write.wait.ID == 0 && s.seen.wait.ID == 0 &&
		// An expired notice write may still land: do not hand the panel over.
		!s.noticeExpired &&
		s.automatic.Status == Confirmed && s.onQuit.Status == Confirmed
	settled := view.Phase == Idle || view.Phase == Available || view.Phase == Ready
	return quiet && settled && view.BlockedBy == "" && (!view.Noticed || view.Notice.BlockedBy == "")
}
