package recovery

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/preservation"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/handoff"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/recovery"
)

const observeUnconfirmed = "PRESERVED_PROFILE_OBSERVATION_UNCONFIRMED\n"

var observedSelection = store.PreservedRecoverySelection{OperationID: "operation", BuildID: build, HandoffDigest: [32]byte{1}}

// inspection is one observation or discovery; visit is what the service
// does with the visitor, and the service fails with err after it.
type inspection struct {
	visit func(func(store.PreservedRecoveryInspection) error) error
	err   error
}

func (i inspection) dependencies(t *testing.T, now time.Time, read, write *time.Time, calls *int, input *store.PreservedRecoveryInput) Dependencies {
	run := func(ctx context.Context, in store.PreservedRecoveryInput, visit func(store.PreservedRecoveryInspection) error) error {
		*calls++
		*input = in
		if deadline, ok := ctx.Deadline(); !ok || !deadline.Equal(now.Add(Timeout)) || !read.Equal(deadline) || !write.Equal(deadline) {
			t.Fatalf("deadline %v, read %v, write %v", deadline, *read, *write)
		}
		if i.visit != nil {
			if err := i.visit(visit); err != nil {
				return err
			}
		}
		return i.err
	}
	started := false
	return Dependencies{BuildID: build, Now: func() time.Time {
		if !started {
			started = true
			return now
		}
		return time.Now()
	}, Observe: func(ctx context.Context, q preservation.ObserveQuery) (*preservation.ObserveResult, error) {
		if err := run(ctx, q.Input, q.Visit); err != nil {
			return nil, err
		}
		return &preservation.ObserveResult{}, nil
	}, Discover: func(ctx context.Context, q preservation.DiscoverQuery) (*preservation.DiscoverResult, error) {
		if err := run(ctx, q.Input, q.Visit); err != nil {
			return nil, err
		}
		return &preservation.DiscoverResult{}, nil
	}}
}

var inspectionEntries = []struct {
	name string
	run  func(Dependencies, []string, io.Reader, io.Writer, io.Writer) int
}{{"observe", RunObserve}, {"discover", RunDiscover}}

func runInspection(t *testing.T, entry func(Dependencies, []string, io.Reader, io.Writer, io.Writer) int, i inspection, stdin string, out *stream) (int, string, int, store.PreservedRecoveryInput) {
	t.Helper()
	var read, write time.Time
	in := &stream{Buffer: bytes.NewBufferString(stdin), read: &read, write: &write}
	out.read, out.write = &read, &write
	calls := 0
	var input store.PreservedRecoveryInput
	var diagnostics bytes.Buffer
	code := entry(i.dependencies(t, time.Now(), &read, &write, &calls, &input), flags(devRoot), in, out, &diagnostics)
	return code, diagnostics.String(), calls, input
}

func visitWith(selection store.PreservedRecoverySelection) func(func(store.PreservedRecoveryInspection) error) error {
	return func(visit func(store.PreservedRecoveryInspection) error) error {
		return visit(store.PreservedRecoveryInspection{Plan: store.PreservedRecoveryPlan{Selection: selection}})
	}
}

func TestInspectionWritesTheObservedSelectionAfterTheService(t *testing.T) {
	selection, _ := json.Marshal(observedSelection)
	want := `{"schema":"farol-preserved-profile-inspection/1","buildId":"build-1","selection":` + string(selection) + `,"recoveryAuthorized":false}` + "\n"
	for _, entry := range inspectionEntries {
		out := &stream{Buffer: &bytes.Buffer{}}
		code, diagnostics, calls, input := runInspection(t, entry.run, inspection{visit: visitWith(observedSelection)}, `{"OwnerID":"owner"}`+"\n", out)
		if code != 0 || diagnostics != "" || calls != 1 || out.String() != want {
			t.Fatalf("%s: exit %d, %q, %d calls, output %s", entry.name, code, diagnostics, calls, out.String())
		}
		if input.OwnerID != "owner" || input.Profile != (recovery.RecoveryProfile{ProfileID: "p1", Root: devRoot, Device: 1, Inode: 2}) {
			t.Fatalf("%s: input %+v", entry.name, input)
		}
	}
}

func TestInspectionRefusesWithTheDiagnosticAndNoLine(t *testing.T) {
	for _, entry := range inspectionEntries {
		for name, c := range map[string]struct {
			i   inspection
			out *stream
		}{
			"refused":              {inspection{err: handoff.Refused}, &stream{Buffer: &bytes.Buffer{}}},
			"refused after visit":  {inspection{visit: visitWith(observedSelection), err: handoff.Refused}, &stream{Buffer: &bytes.Buffer{}}},
			"visitor never called": {inspection{}, &stream{Buffer: &bytes.Buffer{}}},
			"visitor error":        {inspection{visit: func(func(store.PreservedRecoveryInspection) error) error { return errors.New("closed") }}, &stream{Buffer: &bytes.Buffer{}}},
			"write failure":        {inspection{visit: visitWith(observedSelection)}, &stream{Buffer: &bytes.Buffer{}, fail: 1}},
		} {
			code, diagnostics, _, _ := runInspection(t, entry.run, c.i, "{}\n", c.out)
			if code != 1 || diagnostics != observeUnconfirmed || c.out.Len() != 0 {
				t.Errorf("%s %s: exit %d, %q, %q", entry.name, name, code, diagnostics, c.out.String())
			}
		}
		short := &shortStream{stream: stream{Buffer: &bytes.Buffer{}}, n: 5}
		var read, write time.Time
		short.read, short.write = &read, &write
		calls := 0
		var input store.PreservedRecoveryInput
		var diagnostics bytes.Buffer
		d := inspection{visit: visitWith(observedSelection)}.dependencies(t, time.Now(), &read, &write, &calls, &input)
		if code := entry.run(d, flags(devRoot), &stream{Buffer: bytes.NewBufferString("{}\n"), read: &read, write: &write}, short, &diagnostics); code != 1 || diagnostics.String() != observeUnconfirmed {
			t.Errorf("%s short write: exit %d, %q", entry.name, code, diagnostics.String())
		}
	}
}

func TestInspectionRefusesFlagsSelectionsAndBudget(t *testing.T) {
	for _, entry := range inspectionEntries {
		d := Dependencies{BuildID: build, Now: time.Now, Observe: func(context.Context, preservation.ObserveQuery) (*preservation.ObserveResult, error) {
			t.Fatal("refused input reached the service")
			return nil, nil
		}, Discover: func(context.Context, preservation.DiscoverQuery) (*preservation.DiscoverResult, error) {
			t.Fatal("refused input reached the service")
			return nil, nil
		}}
		for name, args := range map[string][]string{"invalid flags": flags(devRoot)[:8], "installed root": flags(installedRoot), "other build": append(flags(devRoot)[:9:9], "other")} {
			var diagnostics bytes.Buffer
			if code := entry.run(d, args, untouched{t}, untouched{t}, &diagnostics); code != 2 || diagnostics.Len() != 0 {
				t.Errorf("%s %s: exit %d, %q", entry.name, name, code, diagnostics.String())
			}
		}
		cases := map[string]string{"no newline": `{}`, "alias": `{"ownerID":"x"}` + "\n", "two values": `{} {}` + "\n", "profile": `{"Profile":{"Root":"/p"}}` + "\n", "oversize": `{"OwnerID":"` + strings.Repeat("x", 65537) + `"}` + "\n"}
		for name, raw := range malformedSelections([]string{`{"AccessDigest":%s}`, `{"Selection":{"ResultsDigest":%s}}`}) {
			cases[name] = raw + "\n"
		}
		for name, stdin := range cases {
			var read, write time.Time
			out := &stream{Buffer: &bytes.Buffer{}, read: &read, write: &write}
			var diagnostics bytes.Buffer
			if code := entry.run(d, flags(devRoot), &stream{Buffer: bytes.NewBufferString(stdin), read: &read, write: &write}, out, &diagnostics); code != 2 || out.Len() != 0 || diagnostics.Len() != 0 {
				t.Errorf("%s %s: exit %d, %q, %q", entry.name, name, code, out.String(), diagnostics.String())
			}
		}
		d.Now = func() time.Time { return time.Now().Add(-Timeout) }
		var diagnostics bytes.Buffer
		if code := entry.run(d, flags(devRoot), untouched{t}, untouched{t}, &diagnostics); code != 1 || diagnostics.String() != observeUnconfirmed {
			t.Errorf("%s spent budget: exit %d, %q", entry.name, code, diagnostics.String())
		}
	}
}

func TestObserveCommandIsNamed(t *testing.T) {
	d := Dependencies{BuildID: build, Now: time.Now}
	if NewObserve(d).Name != "observe-preserved-profile" {
		t.Fatal("name changed")
	}
	if NewObserve(d).Run(flags(installedRoot), nil, nil, io.Discard) != 2 {
		t.Fatal("the installed namespace was accepted")
	}
}
