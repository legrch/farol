package clock

import (
	"testing"
	"testing/synctest"
	"time"
)

func TestSystemNow(t *testing.T) {
	before := time.Now()
	got := System{}.Now()
	after := time.Now()
	if got.Before(before) || got.After(after) {
		t.Fatalf("Now() = %v, want within [%v, %v]", got, before, after)
	}
	if got.Location() != time.Local {
		t.Fatalf("Now() location = %v, want the local zone as time.Now returns", got.Location())
	}
}

func TestSystemNowMillis(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		time.Sleep(1500 * time.Microsecond)
		if got := (System{}).NowMillis(); got != uint64(time.Now().UnixMilli()) || got == 0 {
			t.Fatalf("NowMillis() = %d, want the wall clock in Unix milliseconds", got)
		}
	})
}

func TestSystemTimerFires(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, stop := System{}.Timer(time.Millisecond)
		time.Sleep(time.Millisecond)
		synctest.Wait()
		select {
		case <-ch:
		default:
			t.Fatal("timer did not fire")
		}
		if stop() {
			t.Fatal("Stop after the event was read reported true")
		}
	})
}

func TestSystemTimerStopBeforeFire(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, stop := System{}.Timer(time.Hour)
		if !stop() {
			t.Fatal("Stop before firing reported false")
		}
		if stop() {
			t.Fatal("second Stop reported true")
		}
		time.Sleep(2 * time.Hour)
		synctest.Wait()
		select {
		case <-ch:
			t.Fatal("stopped timer fired")
		default:
		}
	})
}

func TestSystemTimerStopWithdrawsUnreadEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, stop := System{}.Timer(time.Millisecond)
		time.Sleep(time.Second)
		synctest.Wait()
		if !stop() {
			t.Fatal("Stop of an expired, unread timer reported false")
		}
		select {
		case <-ch:
			t.Fatal("event readable after Stop")
		default:
		}
	})
}

func TestSystemTickerTicksAndStops(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, stop := System{}.Ticker(time.Minute)
		for i := 0; i < 2; i++ {
			time.Sleep(time.Minute)
			synctest.Wait()
			select {
			case <-ch:
			default:
				t.Fatal("ticker did not tick")
			}
		}
		stop()
		time.Sleep(10 * time.Minute)
		synctest.Wait()
		select {
		case <-ch:
			t.Fatal("stopped ticker ticked")
		default:
		}
	})
}

func TestSystemTickerStopWithdrawsUnreadEvent(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ch, stop := System{}.Ticker(time.Minute)
		time.Sleep(time.Minute)
		synctest.Wait()
		stop()
		select {
		case <-ch:
			t.Fatal("event readable after Stop")
		default:
		}
	})
}
