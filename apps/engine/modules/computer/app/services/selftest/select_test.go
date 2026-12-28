package selftest

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"testing"
)

var (
	errOpenInvalid     = errors.New("invalid")
	errOpenUnavailable = errors.New("unavailable")
)

// opening is one connector selection of original in work at generation 7
// whose checks record their order in calls.
func opening(calls *[]string) connectorOpening {
	return connectorOpening{operation: original, workspace: "work", generation: "7", ready: true,
		owner: Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, valid: func(id string) bool { return id != "" && id != "invalid" },
		confirm:    func(context.Context) error { *calls = append(*calls, "confirm"); return nil },
		authority:  func(context.Context) error { *calls = append(*calls, "authority"); return nil },
		repository: &durableStore{}, steps: &stepsDouble{}, origin: "origin",
		invalid: func() error { return errOpenInvalid }, unavailable: func() error { return errOpenUnavailable }}
}

func TestOpenExecutionBindsTheVersionFourPlanToTheRootOwner(t *testing.T) {
	h := newHarness(t, context.Background())
	var calls []string
	out, err := h.v.openExecution(context.Background(), opening(&calls))
	if err != nil || out.Binding() != testBinding(4) || out.e.plan == nil || out.e.plan.version != 4 || out.e.origin != "origin" {
		t.Fatal("opened", out, err)
	}
	if !slices.Equal(calls, []string{"confirm", "authority"}) {
		t.Fatal("checks", calls)
	}
	// The preflight repeats the slot check, then the authority check, and
	// stops at the first refusal.
	calls = nil
	if err := PreflightOf(out)(context.Background()); err != nil || !slices.Equal(calls, []string{"confirm", "authority"}) {
		t.Fatal("preflight", calls, err)
	}
	if store := out.e.repository.(*durableStore); store.admits != 0 || store.saves != 0 || store.loads != 0 || store.markerAdmissions != 0 {
		t.Fatal("opening touched the store")
	}
}

// The preflight stops at a refusing slot check: the authority is not
// consulted.
func TestOpenExecutionPreflightStopsAtTheSlotCheck(t *testing.T) {
	h := newHarness(t, context.Background())
	var calls []string
	refused := errors.New("slot moved")
	moved := false
	cmd := opening(&calls)
	cmd.confirm = func(context.Context) error {
		calls = append(calls, "confirm")
		if moved {
			return refused
		}
		return nil
	}
	out, err := h.v.openExecution(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	calls, moved = nil, true
	if err := PreflightOf(out)(context.Background()); err != refused || !slices.Equal(calls, []string{"confirm"}) {
		t.Fatal("preflight", calls, err)
	}
}

func TestOpenExecutionRefusals(t *testing.T) {
	refused := errors.New("authority refused")
	for name, c := range map[string]struct {
		edit  func(*connectorOpening)
		err   error
		calls []string
	}{
		"no parts":          {func(c *connectorOpening) { c.confirm = nil }, ErrUnavailable, nil},
		"no refusals":       {func(c *connectorOpening) { c.invalid = nil }, ErrUnavailable, nil},
		"not ready":         {func(c *connectorOpening) { c.ready = false }, errOpenUnavailable, nil},
		"invalid operation": {func(c *connectorOpening) { c.operation = "invalid" }, errOpenUnavailable, nil},
		"invalid workspace": {func(c *connectorOpening) { c.workspace = "" }, errOpenUnavailable, nil},
		"leading zero":      {func(c *connectorOpening) { c.generation = "07" }, errOpenInvalid, []string{"confirm"}},
		"unsafe generation": {func(c *connectorOpening) { c.generation = "9007199254740992" }, errOpenInvalid, []string{"confirm"}},
		"authority refused": {func(c *connectorOpening) { c.authority = func(context.Context) error { return refused } }, refused, []string{"confirm"}},
		"no repository":     {func(c *connectorOpening) { c.repository = nil }, errOpenUnavailable, []string{"confirm", "authority"}},
		"no owner":          {func(c *connectorOpening) { c.owner = Owner{} }, errOpenInvalid, []string{"confirm", "authority"}},
		"no steps":          {func(c *connectorOpening) { c.steps = nil }, errOpenUnavailable, []string{"confirm", "authority"}},
	} {
		h := newHarness(t, context.Background())
		var calls []string
		cmd := opening(&calls)
		c.edit(&cmd)
		if out, err := h.v.openExecution(context.Background(), cmd); out != nil || err != c.err || !slices.Equal(calls, c.calls) {
			t.Fatal(name, out, err, calls)
		}
	}
}

func TestSelectConnectorRetainsTheOriginalAndMapsRegistryRefusals(t *testing.T) {
	h := newHarness(t, context.Background())
	var calls []string
	first, err := h.v.selectConnector(context.Background(), opening(&calls))
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.v.selectConnector(context.Background(), opening(&calls))
	if err != nil || again != first {
		t.Fatal("a duplicate call built a new owner", err)
	}
	other := opening(&calls)
	other.workspace = "other"
	if out, err := h.v.selectConnector(context.Background(), other); out != nil || err != errOpenInvalid {
		t.Fatal("conflict", out, err)
	}
	notReady := opening(&calls)
	notReady.ready = false
	if out, err := h.v.selectConnector(context.Background(), notReady); out != nil || err != errOpenUnavailable {
		t.Fatal("refused opening", out, err)
	}
	for i := range registryCapacity - 1 {
		cmd := opening(&calls)
		cmd.operation = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+2)
		if _, err := h.v.selectConnector(context.Background(), cmd); err != nil {
			t.Fatal(i, err)
		}
	}
	full := opening(&calls)
	full.operation = "00000000-0000-4000-8000-999999999999"
	if out, err := h.v.selectConnector(context.Background(), full); out != nil || err != errOpenUnavailable {
		t.Fatal("full registry", out, err)
	}
}
