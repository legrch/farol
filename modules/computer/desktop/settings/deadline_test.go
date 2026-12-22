package settings

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	delivery "github.com/legrch/farol/modules/computer/app/services/settingsdelivery"
)

func TestSettingsDeliveryCallDeadline(t *testing.T) {
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	at := func(d time.Duration) string { return strconv.FormatInt(time.Now().Add(d).UnixMilli(), 10) }
	for name, attempt := range map[string]struct {
		ctx      context.Context
		deadline string
	}{
		"nil-context":   {nil, at(time.Second)},
		"ended-context": {ended, at(time.Second)},
		"not-decimal":   {context.Background(), "soon"},
		"inexact":       {context.Background(), "9007199254740992"},
		"past":          {context.Background(), at(-time.Millisecond)},
		"too-far":       {context.Background(), at(16 * time.Second)},
	} {
		if call, stop, err := callContext(attempt.ctx, attempt.deadline); call != nil || stop != nil || !errors.Is(err, delivery.ErrInvalid) {
			t.Fatal(name, err)
		}
	}
	deadline := at(14 * time.Second)
	call, stop, err := callContext(context.Background(), deadline)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if until, ok := call.Deadline(); !ok || strconv.FormatInt(until.UnixMilli(), 10) != deadline {
		t.Fatal("deadline changed", until)
	}
}
