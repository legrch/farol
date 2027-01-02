package exchange

import (
	"context"
	"errors"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
)

func TestHandOutRacingTheDeadlineIsOneOrTheOther(t *testing.T) {
	b, _, command := exchangeFixture(t)
	attach(t, b)
	for i := range 300 {
		until := time.Now().Add(3 * time.Millisecond)
		command.DeadlineMillis = uint64(until.UnixMilli())
		given := make(chan bool, 1)
		go func() {
			time.Sleep(time.Until(time.UnixMilli(until.UnixMilli())) + time.Duration(i%21-10)*20*time.Microsecond)
			call, _ := b.FindNext(context.Background(), uint64(time.Now().Add(20*time.Millisecond).UnixMilli()))
			given <- call != nil
		}()
		_, err := b.Exchange(context.Background(), command)
		if err == nil || errors.Is(err, clientport.ErrNotHandedOut) == <-given {
			t.Fatal("the answer contradicts the hand-out", err)
		}
	}
}
