package custody

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"testing"

	computerv1 "github.com/legrch/farol/gen/computer/v1"
	wire "github.com/legrch/farol/gen/desktop/v1"
)

func TestAKeyIsSavedOnceUnderItsOperation(t *testing.T) {
	r := route(t)
	key := marker
	// Another change holds the authority, whatever the request says of it.
	r.owned.taken = true
	_, answer := r.call("computer.custody.configure", "operation-1", change(&key))
	if answer.Status != "refused" || said(answer.Code) != "AUTHORITY_CHANGE_IN_PROGRESS" || len(r.keys.saved) != 0 {
		t.Fatal("unreserved", answer.Status, said(answer.Code))
	}
	if outcome, _ := r.call("computer.custody.configure", "operation-1", change(&key)); outcome.Status != "unknown" || outcome.Code != codeRepeated || len(r.keys.saved) != 0 {
		t.Fatal("repeated", outcome.Status, outcome.Code)
	}
	r.owned.taken = false
	_, answer = r.call("computer.custody.configure", "operation-2", change(&key))
	if r.owned.taken || answer.Status != "done" || answer.Code != nil || answer.State.Sequence != "1" {
		t.Fatal(answer.Status, said(answer.Code))
	}
	if len(r.keys.saved) != 1 || r.keys.saved[0].Reveal() != marker {
		t.Fatal("the key file holds another value")
	}
	_, answer = r.call("computer.custody.settle", "operation-3", struct{}{})
	if answer.Status != "done" || answer.Stored == nil || !*answer.Stored {
		t.Fatal("settle", answer.Status, said(answer.Code))
	}
}

func TestOnlyTheNamedRecoverySettlesAFailedSettlement(t *testing.T) {
	const waitingTunnel = "tunnel_ui_fixture"
	records, file := records(t)
	// Reload the saved generation so it differs from the revision.
	file.saved = file.saved.With("connectors.secureMcp.generation", uint64(7))
	records.Initialize(t.Context(), false)
	r := over(t, records)
	// The key is saved and the write after it fails.
	r.keys.stored = func() { file.refuses = true }
	key := marker
	change := wire.ComputerCustodyConfigure{
		TunnelId: waitingTunnel,
		Key:      &key,
	}
	_, answer := r.call("computer.custody.configure", "configure-1", change)
	held := answer.Recovery
	if answer.Status != "unknown" || held == nil || held.TunnelId == nil || *held.TunnelId != waitingTunnel ||
		held.Generation != strconv.FormatUint(file.saved.Count("connectors.secureMcp.generation"), 10) ||
		held.Revision != strconv.FormatUint(file.saved.Count("revision"), 10) || held.Generation == held.Revision {
		t.Fatalf("a failed settlement: %s %s %+v", answer.Status, said(answer.Code), held)
	}
	file.refuses, r.keys.stored = false, nil
	other := "tunnel_other"
	named := func(change func(*wire.ComputerCustodyRecovery)) wire.ComputerCustodyConfigure {
		recovery := *held
		change(&recovery)
		return wire.ComputerCustodyConfigure{
			TunnelId: waitingTunnel,
			Key:      &key,
			Setup:    &wire.ComputerCustodySetup{Recovery: &recovery},
		}
	}
	for label, change := range map[string]func(*wire.ComputerCustodyRecovery){
		"generation":    func(r *wire.ComputerCustodyRecovery) { r.Generation = held.Revision },
		"revision":      func(r *wire.ComputerCustodyRecovery) { r.Revision = held.Generation },
		"tunnel":        func(r *wire.ComputerCustodyRecovery) { r.TunnelId = &other },
		"absent-tunnel": func(r *wire.ComputerCustodyRecovery) { r.TunnelId = nil },
	} {
		_, answer = r.call("computer.custody.configure", "named-"+label, named(change))
		if answer.Status != "refused" || answer.Recovery == nil || !file.saved.Flag("setup.connect.outcomeUnknown") {
			t.Fatal(label, answer.Status, said(answer.Code))
		}
	}
	// A setup that names no recovery is still a setup.
	_, answer = r.call("computer.custody.configure", "named-none", wire.ComputerCustodyConfigure{
		TunnelId: waitingTunnel,
		Key:      &key,
		Setup:    &wire.ComputerCustodySetup{},
	})
	if answer.Status != "refused" || answer.Recovery == nil || !file.saved.Flag("setup.connect.outcomeUnknown") {
		t.Fatal("no recovery named", answer.Status, said(answer.Code))
	}
	_, answer = r.call("computer.custody.configure", "named-exactly", named(func(*wire.ComputerCustodyRecovery) {}))
	if answer.Status != "done" || answer.Recovery != nil || file.saved.Flag("setup.connect.outcomeUnknown") || len(r.keys.saved) != 1 {
		t.Fatal("the named settlement", answer.Status, said(answer.Code))
	}
}

// The message that brought the key holds it no longer once the owner is asked:
// whatever prints it then prints no key.
func TestTheKeyLeavesTheMessageThatBroughtIt(t *testing.T) {
	r := route(t)
	key := marker
	in := &computerv1.CustodyConfigure{
		TunnelId: change(nil).TunnelId,
		Key:      &key,
	}
	r.keys.stored = func() {
		if in.Key != nil || strings.Contains(fmt.Sprintf("%v %+v", in, in), marker) {
			t.Error("the message still holds the key")
		}
	}
	if _, err := r.server.Configure(t.Context(), in); err != nil {
		t.Fatal(err)
	}
	if len(r.keys.saved) != 1 || r.keys.saved[0].Reveal() != marker {
		t.Fatal("the key was not saved")
	}
}

type freshIDs func() string

func (f freshIDs) NewID() string {
	return f()
}

type clientExit func(context.Context) error

func (f clientExit) Left(ctx context.Context) error {
	return f(ctx)
}
