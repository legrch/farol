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
func opening(calls *[]string) OpenExecutionCommand {
	return OpenExecutionCommand{OperationID: original, Workspace: "work", Generation: "7", Ready: true,
		Owner: Owner{OwnerID: "owner", ProfileID: "profile", ComputerID: "computer"}, Valid: func(id string) bool { return id != "" && id != "invalid" },
		Confirm:    func(context.Context) error { *calls = append(*calls, "confirm"); return nil },
		Authority:  func(context.Context) error { *calls = append(*calls, "authority"); return nil },
		Repository: &durableStore{}, Steps: &stepsDouble{}, Origin: "origin",
		Invalid: func() error { return errOpenInvalid }, Unavailable: func() error { return errOpenUnavailable }}
}

func TestOpenExecutionBindsTheVersionFourPlanToTheRootOwner(t *testing.T) {
	h := newHarness(t, context.Background())
	var calls []string
	out, err := h.v.OpenExecution(context.Background(), opening(&calls))
	if err != nil || out.Execution.Binding() != testBinding(4) || out.Execution.e.plan == nil || out.Execution.e.plan.version != 4 || out.Execution.e.origin != "origin" {
		t.Fatal("opened", out, err)
	}
	if !slices.Equal(calls, []string{"confirm", "authority"}) {
		t.Fatal("checks", calls)
	}
	// The preflight repeats the slot check, then the authority check, and
	// stops at the first refusal.
	calls = nil
	if err := PreflightOf(out.Execution)(context.Background()); err != nil || !slices.Equal(calls, []string{"confirm", "authority"}) {
		t.Fatal("preflight", calls, err)
	}
	if store := out.Execution.e.repository.(*durableStore); store.admits != 0 || store.saves != 0 || store.loads != 0 || store.markerAdmissions != 0 {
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
	cmd.Confirm = func(context.Context) error {
		calls = append(calls, "confirm")
		if moved {
			return refused
		}
		return nil
	}
	out, err := h.v.OpenExecution(context.Background(), cmd)
	if err != nil {
		t.Fatal(err)
	}
	calls, moved = nil, true
	if err := PreflightOf(out.Execution)(context.Background()); err != refused || !slices.Equal(calls, []string{"confirm"}) {
		t.Fatal("preflight", calls, err)
	}
}

func TestOpenExecutionRefusals(t *testing.T) {
	refused := errors.New("authority refused")
	for name, c := range map[string]struct {
		edit  func(*OpenExecutionCommand)
		err   error
		calls []string
	}{
		"no parts":          {func(c *OpenExecutionCommand) { c.Confirm = nil }, ErrUnavailable, nil},
		"no refusals":       {func(c *OpenExecutionCommand) { c.Invalid = nil }, ErrUnavailable, nil},
		"not ready":         {func(c *OpenExecutionCommand) { c.Ready = false }, errOpenUnavailable, nil},
		"invalid operation": {func(c *OpenExecutionCommand) { c.OperationID = "invalid" }, errOpenUnavailable, nil},
		"invalid workspace": {func(c *OpenExecutionCommand) { c.Workspace = "" }, errOpenUnavailable, nil},
		"leading zero":      {func(c *OpenExecutionCommand) { c.Generation = "07" }, errOpenInvalid, []string{"confirm"}},
		"unsafe generation": {func(c *OpenExecutionCommand) { c.Generation = "9007199254740992" }, errOpenInvalid, []string{"confirm"}},
		"authority refused": {func(c *OpenExecutionCommand) { c.Authority = func(context.Context) error { return refused } }, refused, []string{"confirm"}},
		"no repository":     {func(c *OpenExecutionCommand) { c.Repository = nil }, errOpenUnavailable, []string{"confirm", "authority"}},
		"no owner":          {func(c *OpenExecutionCommand) { c.Owner = Owner{} }, errOpenInvalid, []string{"confirm", "authority"}},
		"no steps":          {func(c *OpenExecutionCommand) { c.Steps = nil }, errOpenUnavailable, []string{"confirm", "authority"}},
	} {
		h := newHarness(t, context.Background())
		var calls []string
		cmd := opening(&calls)
		c.edit(&cmd)
		if out, err := h.v.OpenExecution(context.Background(), cmd); out != nil || err != c.err || !slices.Equal(calls, c.calls) {
			t.Fatal(name, out, err, calls)
		}
	}
}

func TestSelectConnectorRetainsTheOriginalAndMapsRegistryRefusals(t *testing.T) {
	h := newHarness(t, context.Background())
	var calls []string
	first, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: opening(&calls)})
	if err != nil {
		t.Fatal(err)
	}
	again, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: opening(&calls)})
	if err != nil || again.Execution != first.Execution {
		t.Fatal("a duplicate call built a new owner", err)
	}
	other := opening(&calls)
	other.Workspace = "other"
	if out, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: other}); out != nil || err != errOpenInvalid {
		t.Fatal("conflict", out, err)
	}
	notReady := opening(&calls)
	notReady.Ready = false
	if out, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: notReady}); out != nil || err != errOpenUnavailable {
		t.Fatal("refused opening", out, err)
	}
	for i := range registryCapacity - 1 {
		cmd := opening(&calls)
		cmd.OperationID = fmt.Sprintf("00000000-0000-4000-8000-%012d", i+2)
		if _, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: cmd}); err != nil {
			t.Fatal(i, err)
		}
	}
	full := opening(&calls)
	full.OperationID = "00000000-0000-4000-8000-999999999999"
	if out, err := h.v.SelectConnector(context.Background(), SelectConnectorCommand{Open: full}); out != nil || err != errOpenUnavailable {
		t.Fatal("full registry", out, err)
	}
}
