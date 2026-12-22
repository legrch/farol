package update

func (t *turn) initialize(ticket ticket) {
	if t.initialized || t.lane.busy || t.closing() {
		t.done(ticket)
		return
	}
	t.begin(initializing, ticket)
	if t.ports.ReadOnQuit {
		t.send(Effect{Kind: ReadQuitPreference})
		return
	}
	t.askAutomatic()
}

func (t *turn) readOnQuit(answer Answer) {
	preference, ok := answer.(Preference)
	switch {
	case !ok:
		t.onQuit = blockedPreference("UPDATE_QUIT_PREFERENCE_UNREADABLE")
	case preference.Status == Confirmed && preference.Scope == OnNormalQuit && preference.Code == "":
		t.onQuit = preference
	case (preference.Status == PreferenceBlocked || preference.Status == PreferenceUnknown) && !preference.Enabled &&
		preference.Scope == "" && wellFormed(preference.Code):
		t.onQuit = preference
	default:
		t.onQuit = blockedPreference("UPDATE_QUIT_PREFERENCE_INVALID")
	}
	t.askAutomatic()
}

func (t *turn) askAutomatic() {
	if t.ports.ReadAutomatic {
		t.send(Effect{Kind: ReadAutomatic})
		return
	}
	t.send(Effect{Kind: RecoverRetained})
}

func (t *turn) readAutomatic(answer Answer) {
	preference, ok := answer.(Preference)
	switch {
	case ok && preference.Status == Confirmed && (preference.Scope == "" || preference.Scope == DownloadAndInstall):
		t.automatic = preference
	case ok && (preference.Status == PreferenceBlocked || preference.Status == PreferenceUnknown) && !preference.Enabled:
		t.automatic = preference
	default:
		t.automatic = blockedPreference("UPDATE_AUTOMATIC_PREFERENCE_UNREADABLE")
	}
	t.send(Effect{Kind: RecoverRetained})
}

// recovered publishes what startup recovery found. It never downloads or
// dispatches anything.
func (t *turn) recovered(answer Answer) {
	view := failedView("UPDATE_RECOVERY_UNAVAILABLE", true)
	switch value := answer.(type) {
	case Refused:
		view = failedView(value.Code, value.Recovery != NotRequired)
	case Restored:
		switch {
		case value.RecoveryVersion != "":
			view = View{Phase: Recovery, Version: value.RecoveryVersion}
		case value.Retained:
			t.ready, t.retained = value.Package, true
			view = View{Phase: Ready, Version: value.Package.Version, Deferred: true, Notes: value.Package.Notes}
		case value.RollbackVersion != "":
			t.rollback = value.RollbackVersion
			view = View{Phase: Idle, RollbackVersion: value.RollbackVersion}
		default:
			t.initializedNow()
			return
		}
	}
	t.present(view, recorded)
}

func (t *turn) initializedNow() {
	t.initialized = true
	ticket := t.lane.ticket
	t.lane = lane{}
	if !t.closing() && (t.ports.ReadAutomatic || t.ports.ReadOnQuit) {
		t.tell(Effect{Kind: Publish, View: t.View()})
	}
	t.done(ticket)
}
