package clock

import (
	"context"
	"errors"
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

// The spellings are Date.prototype.toISOString's.
func TestStamp(t *testing.T) {
	const furthest = 8_640_000_000_000_000
	for _, c := range []struct {
		at   time.Time
		want string
	}{
		{time.Date(2026, 9, 18, 19, 0, 0, 7_999_999, time.FixedZone("", 3*3600)), "2026-09-18T16:00:00.007Z"},
		{time.Unix(0, -1), "1969-12-31T23:59:59.999Z"},
		{time.Date(7, 1, 2, 3, 4, 5, 0, time.UTC), "0007-01-02T03:04:05.000Z"},
		{time.Date(10_000, 1, 1, 0, 0, 0, 0, time.UTC), "+010000-01-01T00:00:00.000Z"},
		{time.Date(-1, 1, 1, 0, 0, 0, 0, time.UTC), "-000001-01-01T00:00:00.000Z"},
		{time.UnixMilli(furthest), "+275760-09-13T00:00:00.000Z"},
		{time.UnixMilli(-furthest), "-271821-04-20T00:00:00.000Z"},
	} {
		got, ok := Stamp(c.at)
		if !ok || got != c.want {
			t.Error(got, ok, c.want)
		}
		back, ok := Unstamp(got)
		if !ok || back.UnixMilli() != c.at.UnixMilli() || back.Location() != time.UTC {
			t.Error("read back", got, back, ok)
		}
	}
	for _, at := range []time.Time{time.UnixMilli(furthest + 1), time.UnixMilli(-furthest - 1)} {
		if got, ok := Stamp(at); ok {
			t.Error(got)
		}
	}
	for _, value := range []string{
		"", "+", "2026", "-000000-01-01T00:00:00.000Z", "2026-09-18T16:00:00,000Z", "2026-09-18T6:00:00.000Z",
		"+275760-09-13T00:00:00.001Z", "2025-02-29T00:00:00.000Z",
	} {
		if at, ok := Unstamp(value); ok || !at.IsZero() {
			t.Error("accepted", value)
		}
	}
}

func TestSystemWaitEndsWithTheTimeOrTheContext(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		begun := time.Now()
		if err := (System{}).Wait(t.Context(), time.Minute); err != nil || time.Since(begun) != time.Minute {
			t.Fatal(err, time.Since(begun))
		}
		cause := errors.New("withdrawn")
		ctx, cancel := context.WithCancelCause(t.Context())
		time.AfterFunc(time.Second, func() { cancel(cause) })
		if err := (System{}).Wait(ctx, time.Minute); !errors.Is(err, cause) || time.Since(begun) != 61*time.Second {
			t.Fatal(err, time.Since(begun))
		}
	})
}
