package publication

import "testing"

func TestPublicationChangesWakeReaders(t *testing.T) {
	for name, change := range map[string]func(*Capability){
		"withdrawal in progress": func(s *Capability) { s.bar() },
		"withdrawn":              func(s *Capability) { _, _ = s.Withdraw() },
		"uncertainty":            func(s *Capability) { s.Poison() },
		"commit": func(s *Capability) {
			fence, err := s.Withdraw()
			if err != nil {
				t.Fatal(err)
			}
			watch := s.Changed()
			if err := s.commit(fence, false, nil); err != nil {
				t.Fatal(err)
			}
			select {
			case <-watch:
			default:
				t.Fatal("commit did not wake the reader")
			}
		},
		"crossed": func(s *Capability) { _ = s.commit(0, false, nil) },
	} {
		svc := newLeasing(t).svc
		before := svc.Changed()
		change(svc)
		select {
		case <-before:
		default:
			t.Error(name)
		}
		if before == svc.Changed() {
			t.Error("reused a closed subscription", name)
		}
	}
}
