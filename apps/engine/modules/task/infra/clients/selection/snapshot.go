package selection

// rebound changes the selection. A bound follow-up, interrupt or message witness
// covers the whole selection, so it moves with it; any other witness is left as
// it was for check to judge.
func (s AuthoritySnapshot) rebound(change func(*Selection)) AuthoritySnapshot {
	followup, interrupt := s.Followup.Selection == s.Selection, s.Interrupt.Selection == s.Selection
	message := s.Message.Selection == s.Selection
	change(&s.Selection)
	if followup {
		s.Followup.Selection = s.Selection
	}
	if interrupt {
		s.Interrupt.Selection = s.Selection
	}
	if message {
		s.Message.Selection = s.Selection
	}
	return s
}
