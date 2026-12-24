package update

// mayDownload is the present consent for a download nobody asked for: a
// confirmed opt-in and no choice still being written.
func (t *turn) mayDownload() bool {
	return t.write.wait.ID == 0 && t.automaticEnabled()
}

// mayInstall is the same for installing when idle.
func (t *turn) mayInstall() bool {
	return t.mayDownload() && t.automatic.Scope == DownloadAndInstall
}

// write is the one outstanding preference write of either choice.
type write struct {
	wait   Effect
	ticket ticket
}

func blockedPreference(code string) Preference {
	return Preference{Status: PreferenceBlocked, Code: code}
}

// settledPreference is what a written choice leaves behind: the choice, or a
// fenced non-consent.
func settledPreference(result Preference) Preference {
	switch result.Status {
	case Confirmed:
		return result
	case PreferenceUnknown:
		return Preference{Status: PreferenceUnknown, Code: result.Code}
	default:
		return blockedPreference(result.Code)
	}
}

// writeRefusals are one choice's own codes for a write that cannot start.
type writeRefusals struct{ unavailable, unsupported string }

var (
	automaticRefusals = writeRefusals{"UPDATE_AUTOMATIC_PREFERENCE_UNAVAILABLE", "UPDATE_AUTOMATIC_PREFERENCE_UNSUPPORTED"}
	onQuitRefusals    = writeRefusals{"UPDATE_QUIT_PREFERENCE_UNAVAILABLE", "UPDATE_QUIT_PREFERENCE_UNSUPPORTED"}
)

// refuseWrite is why a choice cannot be written now, or the zero preference.
// An unknown choice is answered first and never rewritten.
func (t *turn) refuseWrite(held Preference, unavailable, supported bool, codes writeRefusals) Preference {
	switch {
	case unavailable || t.closing() || !t.initialized || t.write.wait.ID != 0:
		return Preference{Status: PreferenceRefused, Code: codes.unavailable}
	case !supported:
		return Preference{Status: PreferenceRefused, Code: codes.unsupported}
	case held.Status == PreferenceBlocked:
		return Preference{Status: PreferenceRefused, Code: held.Code}
	default:
		return Preference{}
	}
}

func (t *turn) setAutomatic(ticket ticket, enabled bool, scope Scope) {
	refused := Preference{}
	switch {
	case t.automatic.Status == PreferenceUnknown:
		refused = Preference{Status: PreferenceUnknown, Code: t.automatic.Code}
	case scope != "" && scope != DownloadAndInstall:
		refused = Preference{Status: PreferenceRefused, Code: "UPDATE_AUTOMATIC_PREFERENCE_INVALID"}
	default:
		refused = t.refuseWrite(t.automatic, t.view.Phase == Applying, t.ports.WriteAutomatic, automaticRefusals)
	}
	if refused.Status != "" {
		t.answerWrite(ticket, refused)
		return
	}
	t.automatic = blockedPreference("UPDATE_AUTOMATIC_PREFERENCE_WRITING")
	t.write = write{wait: t.issue(Effect{Kind: WriteAutomatic, Enabled: enabled, Scope: scope}), ticket: ticket}
}

func (t *turn) setOnQuit(ticket ticket, enabled bool) {
	refused := Preference{}
	if t.onQuit.Status == PreferenceUnknown {
		refused = Preference{Status: PreferenceUnknown, Code: t.onQuit.Code}
	} else {
		refused = t.refuseWrite(t.onQuit, false, t.ports.WriteOnQuit, onQuitRefusals)
	}
	if refused.Status != "" {
		t.answerWrite(ticket, refused)
		return
	}
	t.onQuit = blockedPreference("UPDATE_QUIT_PREFERENCE_WRITING")
	t.write = write{wait: t.issue(Effect{Kind: WriteQuitPreference, Enabled: enabled}), ticket: ticket}
}

func (t *turn) answerWrite(ticket ticket, result Preference) {
	t.complete(Completion{Call: ticket.call, Command: ticket.command, Written: result})
}

// automaticAck must echo exactly the enabled value and scope.
func automaticAck(answer Answer, asked Effect) Preference {
	result, ok := answer.(Preference)
	if ok && result.Status == Confirmed {
		if result.Enabled != asked.Enabled || result.Scope != asked.Scope || result.Code != "" {
			return Preference{Status: PreferenceUnknown, Code: "UPDATE_AUTOMATIC_PREFERENCE_ACK_MISMATCH"}
		}
		return result
	}
	if ok && (result.Status == PreferenceRefused || result.Status == PreferenceUnknown) && result.Code != "" {
		return Preference{Status: result.Status, Code: result.Code}
	}
	return Preference{Status: PreferenceUnknown, Code: "UPDATE_AUTOMATIC_PREFERENCE_OUTCOME_UNKNOWN"}
}

// onQuitAck must echo the asked value in its own scope.
func onQuitAck(answer Answer, asked Effect) Preference {
	result, ok := answer.(Preference)
	switch {
	case !ok:
		return Preference{Status: PreferenceUnknown, Code: "UPDATE_QUIT_PREFERENCE_OUTCOME_UNKNOWN"}
	case result.Status == Confirmed && result.Scope == OnNormalQuit && result.Enabled == asked.Enabled && result.Code == "":
		return result
	case (result.Status == PreferenceRefused || result.Status == PreferenceUnknown) && !result.Enabled && result.Scope == "" &&
		wellFormed(result.Code):
		return result
	default:
		return Preference{Status: PreferenceUnknown, Code: "UPDATE_QUIT_PREFERENCE_ACK_MISMATCH"}
	}
}

func (t *turn) written(answer Answer) {
	ended := t.write
	t.write = write{}
	automatic := ended.wait.Kind == WriteAutomatic
	var result Preference
	if automatic {
		result = automaticAck(answer, ended.wait)
		t.automatic = settledPreference(result)
	} else {
		result = onQuitAck(answer, ended.wait)
		t.onQuit = settledPreference(result)
	}
	if _, abandoned := answer.(Expired); abandoned {
		t.abandon(result.Code)
	}
	if !t.closing() {
		t.tell(Effect{Kind: Publish, View: t.View()})
	}
	if automatic && result.Status == Confirmed && result.Enabled {
		t.wake = true
	}
	t.answerWrite(ended.ticket, result)
}
