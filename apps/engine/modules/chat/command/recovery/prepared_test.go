//go:build darwin || linux

package recovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/recovery"
	domainrecovery "github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

func TestInspectPreparedRefusesBeforeTheDeadline(t *testing.T) {
	reads := 0
	d := Dependencies{BuildID: build, Now: func() time.Time { reads++; return time.Now() }, InspectPrepared: func(context.Context, recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
		t.Fatal("refused input reached the service")
		return nil, nil
	}}
	cases := map[string]struct {
		args  []string
		stdin io.Reader
	}{
		"invalid flags":  {flags(devRoot)[:8], untouched{t}},
		"installed root": {flags(installedRoot), untouched{t}},
		"alias":          {flags(devRoot), strings.NewReader(`{"original":{}}`)},
		"profile":        {flags(devRoot), strings.NewReader(`{"Original":{"Profile":{"Root":"/p"}}}`)},
		"trailing":       {flags(devRoot), strings.NewReader(`{} {}`)},
	}
	fields := []string{`{"PendingSHA":%s}`}
	for _, field := range selectionDigests {
		fields = append(fields, `{"Original":`+field+`}`)
	}
	for name, raw := range malformedSelections(fields) {
		cases[name] = struct {
			args  []string
			stdin io.Reader
		}{flags(devRoot), strings.NewReader(raw)}
	}
	for name, c := range cases {
		var diagnostics bytes.Buffer
		if code := RunInspectPrepared(d, c.args, c.stdin, untouched{t}, &diagnostics); code != 2 || diagnostics.Len() != 0 {
			t.Errorf("%s: exit %d, %q", name, code, diagnostics.String())
		}
	}
	if reads != 0 {
		t.Fatalf("the deadline started before parsing finished (%d reads)", reads)
	}
}

func TestInspectPreparedWritesOnlyAfterEveryClaimClosed(t *testing.T) {
	now := time.Now()
	observed := store.PreparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1", ObserverBuildID: build, ProfileID: "p1"}
	var out bytes.Buffer
	d := Dependencies{BuildID: build, Now: func() time.Time { return now }, InspectPrepared: func(ctx context.Context, cmd recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(now.Add(Timeout)) {
			t.Fatalf("deadline %v, %v", deadline, ok)
		}
		if cmd.Input.Original.Profile != (domainrecovery.RecoveryProfile{ProfileID: "p1", Root: devRoot, Device: 1, Inode: 2}) || cmd.Input.OriginalSteps != 3 {
			t.Fatalf("selection = %+v", cmd.Input)
		}
		if err := cmd.Visit(observed); err != nil || out.Len() != 0 {
			t.Fatal("written inside the claims", err)
		}
		return &recovery.InspectPreparedResult{}, nil
	}}
	var diagnostics bytes.Buffer
	if code := RunInspectPrepared(d, flags(devRoot), strings.NewReader(`{"OriginalSteps":3}`), &out, &diagnostics); code != 0 || diagnostics.Len() != 0 {
		t.Fatalf("exit %d, %q", code, diagnostics.String())
	}
	if !strings.HasPrefix(out.String(), `{"schema":"farol-prepared-empty-inspection/1","observerBuildId":"build-1","profileId":"p1",`) || !strings.HasSuffix(out.String(), "}\n") {
		t.Fatalf("output %q", out.String())
	}
}

func TestInspectPreparedMapsRefusalsAndDeliveryFailures(t *testing.T) {
	observed := store.PreparedEmptyInspection{Schema: "farol-prepared-empty-inspection/1"}
	visit := func(_ context.Context, cmd recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
		return &recovery.InspectPreparedResult{}, cmd.Visit(observed)
	}
	for name, c := range map[string]struct {
		inspect     InspectPrepared
		out         io.Writer
		diagnostics string
	}{
		"refused": {func(context.Context, recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
			return nil, errors.New("refused")
		}, &bytes.Buffer{}, "PREPARED_EMPTY_INSPECTION_REFUSED\n"},
		"never visited": {func(context.Context, recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
			return &recovery.InspectPreparedResult{}, nil
		}, &bytes.Buffer{}, "PREPARED_EMPTY_INSPECTION_REFUSED\n"},
		"short write":  {visit, shortWriter{4}, ""},
		"failed write": {visit, failingWriter{}, ""},
		"oversized": {func(_ context.Context, cmd recovery.InspectPreparedCommand) (*recovery.InspectPreparedResult, error) {
			large := observed
			large.ProfileID = strings.Repeat("x", 8192)
			return &recovery.InspectPreparedResult{}, cmd.Visit(large)
		}, &bytes.Buffer{}, ""},
	} {
		var diagnostics bytes.Buffer
		d := Dependencies{BuildID: build, Now: time.Now, InspectPrepared: c.inspect}
		if code := RunInspectPrepared(d, flags(devRoot), strings.NewReader(`{}`), c.out, &diagnostics); code != 1 || diagnostics.String() != c.diagnostics {
			t.Errorf("%s: exit %d, %q", name, code, diagnostics.String())
		}
	}
	if NewInspectPrepared(Dependencies{BuildID: build, Now: time.Now}).Name != "inspect-prepared-empty-recovery" {
		t.Fatal("name changed")
	}
}
