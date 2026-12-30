package settings

func (s *Service) done() Outcome { return s.outcome(Done, "") }

func (s *Service) refused(code string) Outcome { return s.outcome(Refused, code) }

func (s *Service) unknown(code string) Outcome { return s.outcome(Unknown, code) }

func (s *Service) outcome(status Status, code string) Outcome {
	s.mu.lock()
	defer s.mu.unlock()
	shown := s.shown()
	return Outcome{Status: status, Code: code, Document: shown.Document, Steps: shown.Steps, Folders: shown.Folders, Sequence: shown.Sequence, Error: shown.Error, Held: shown.Held, Withheld: shown.Withheld, Stays: shown.Stays, Served: shown.Served}
}
