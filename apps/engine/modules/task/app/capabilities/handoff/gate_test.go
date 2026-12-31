package handoff

import (
	"errors"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestEveryCallerIsAnsweredByTheOneOpening(t *testing.T) {
	opens, inside, resume := 0, make(chan struct{}), make(chan struct{})
	open := opened(func() (int, error) { opens++; close(inside); <-resume; return 7, domain.ErrState })
	answered := make(chan error, 4)
	for range 4 {
		go func() {
			value, err := open()
			if value != 7 {
				err = errors.New("another answer")
			}
			answered <- err
		}()
	}
	<-inside
	close(resume)
	for range 4 {
		if err := <-answered; err != domain.ErrState {
			t.Error(err)
		}
	}
	if opens != 1 {
		t.Fatal("opened", opens)
	}
}
