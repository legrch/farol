package connection

import "testing"

func TestOnlyTheLastJobEndsTheService(t *testing.T) {
	s := &Service{jobs: 2, ended: make(chan struct{}), mu: make(gate, 1)}
	s.leave()
	select {
	case <-s.ended:
		t.Fatal("a job is still running")
	default:
	}
	s.leave()
	select {
	case <-s.ended:
	default:
		t.Fatal("the last job left the service open")
	}
}
