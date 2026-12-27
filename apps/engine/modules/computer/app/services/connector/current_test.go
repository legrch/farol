package connector_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/services/connector"
	check "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func TestTheConnectionOfAFullCheckIsTheRunningOne(t *testing.T) {
	owner, store, _, slot, ready := judging(t)
	asked := ready.document
	first, err := owner.Current(ctx, connector.CurrentQuery{})
	if err != nil || *first != (connector.CurrentResult{App: "app", RuntimeGeneration: "live", ConnectorGeneration: 1, ComputerGeneration: 1}) {
		t.Fatal(first, err)
	}
	if len(store.journal.Entries) != 0 || slot.count() != 0 || ready.document != asked {
		t.Fatal("asking changed something")
	}
	for name, change := range map[string][2]any{
		"another start": {"connectors.secureMcp.runtime.runtimeGeneration", "next"},
		"another app":   {"connectors.secureMcp.chatgptApp.name", "other"},
	} {
		ready.document = asked.With(change[0].(string), change[1])
		if next, err := owner.Current(ctx, connector.CurrentQuery{}); err != nil || *next == *first {
			t.Error(name, next, err)
		}
	}
}

// Every row also holds the causes that come after it, so each names the first.
func TestAFullCheckIsRefusedByItsFirstCause(t *testing.T) {
	const secure = "connectors.secureMcp."
	noApp := func(d *readyDouble) { d.document = d.document.With(secure+"chatgptApp", nil) }
	stopped := func(d *readyDouble) { noApp(d); d.running = false }
	unset := func(d *readyDouble) { stopped(d); d.document = d.document.With(secure+"tunnelId", nil) }
	unresolved := func(path string, value any) func(*readyDouble) {
		return func(d *readyDouble) { unset(d); d.document = d.document.With(path, value) }
	}
	for name, row := range map[string]struct {
		change func(*readyDouble)
		want   error
	}{
		// Before every other cause: a launch whose fence holds no call back.
		"nothing concluded of the fence": {func(d *readyDouble) { d.document, d.fence = nil, nil }, check.CheckUnresolved},
		"a fence that holds nothing": {func(d *readyDouble) {
			unset(d)
			d.fence = &check.FenceRecovery{Status: "kept", Code: "EXECUTION_FENCE_UNRECONCILED"}
		}, check.CheckUnresolved},
		"settings that cannot be shown": {func(d *readyDouble) { d.document = nil }, check.CheckUnreadable},
		"settings that cannot be read": {func(d *readyDouble) {
			d.document = d.document.With("computer.generation", "none")
		}, check.CheckUnreadable},
		"an unconfirmed process":       {func(d *readyDouble) { unset(d); d.unconfirmed = true }, check.CheckUnresolved},
		"an unknown connect step":      {unresolved("setup.connect.outcomeUnknown", true), check.CheckUnresolved},
		"an unknown runtime":           {unresolved(secure+"runtime.state", "outcome_unknown"), check.CheckUnresolved},
		"a pending app check":          {unresolved(secure+"appVerificationPending", true), check.CheckUnresolved},
		"an unknown Computer step":     {unresolved("setup.computer.outcomeUnknown", true), check.CheckUnresolved},
		"an unknown ChatGPT step":      {unresolved("setup.chatgpt.outcomeUnknown", true), check.CheckUnresolved},
		"a folder edit under way":      {unresolved("computer.pendingEdit", document.New()), check.CheckUnresolved},
		"no tunnel":                    {unset, check.CheckNotSetUp},
		"a stopped client":             {stopped, check.CheckNotRunning},
		"an unreachable runtime":       {func(d *readyDouble) { d.document = d.document.With(secure+"runtime.state", "unreachable") }, check.CheckNotRunning},
		"another build":                {func(d *readyDouble) { d.document = d.document.With(secure+"runtime.buildId", "other") }, check.CheckNotRunning},
		"another connector generation": {func(d *readyDouble) { d.document = d.document.With(secure+"generation", uint64(2)) }, check.CheckNotRunning},
		"another Computer generation":  {func(d *readyDouble) { d.document = d.document.With("computer.generation", uint64(2)) }, check.CheckNotRunning},
		"no app":                       {noApp, check.CheckAppRequired},
	} {
		t.Run(name, func(t *testing.T) {
			owner, _, _, _, ready := judging(t)
			row.change(ready)
			if got, err := owner.Current(ctx, connector.CurrentQuery{}); got != nil || !errors.Is(err, row.want) {
				t.Fatal(got, err)
			}
		})
	}
}

// What only a Ping needs to be answered refuses the Ping alone. A connector that
// cannot answer for itself refuses both.
func TestAFullCheckNeedsNeitherAChallengeNorAProof(t *testing.T) {
	const challenge = "connectors.secureMcp.challenge"
	for name, row := range map[string]struct {
		change func(*readyDouble, *checkNativeDouble)
		full   error
		ping   error
	}{
		"a client that ended":               {func(d *readyDouble, _ *checkNativeDouble) { d.running = false }, check.CheckNotRunning, check.CheckNotRunning},
		"a connector that cannot answer":    {func(_ *readyDouble, n *checkNativeDouble) { n.silent = check.ErrUnknown }, check.CheckUnreadable, check.CheckUnreadable},
		"a verification that gave no proof": {func(_ *readyDouble, n *checkNativeDouble) { n.binding.ProofUnconfirmed = true }, nil, check.CheckChallengeUsed},
		"a claimed challenge":               {func(d *readyDouble, _ *checkNativeDouble) { d.claimed = checkDigest }, nil, check.CheckChallengeUsed},
		"claims that cannot be read":        {func(d *readyDouble, _ *checkNativeDouble) { d.unclaimable = errors.New("unsafe") }, nil, check.CheckUnreadable},
		"no challenge":                      {func(d *readyDouble, _ *checkNativeDouble) { d.document = d.document.With(challenge, nil) }, nil, check.CheckChallengeUsed},
		"another challenge": {func(d *readyDouble, _ *checkNativeDouble) {
			d.document = d.document.With(challenge+".challengeSha256", strings.Repeat("e", 64))
		}, nil, check.CheckChallengeUsed},
		"a proof over another folder": {func(_ *readyDouble, n *checkNativeDouble) {
			n.binding.ProofCurrent, n.binding.ProofWorkspaceID = true, "other"
		}, nil, check.CheckOwnerChanged},
	} {
		t.Run(name, func(t *testing.T) {
			owner, store, native, slot, ready := judging(t)
			row.change(ready, native)
			if got, err := owner.Current(ctx, connector.CurrentQuery{}); !errors.Is(err, row.full) || (got == nil) != (row.full != nil) {
				t.Fatal(got, err)
			}
			if _, first, err := owner.Claim(ctx, checkID, checkDigest); first || !errors.Is(err, row.ping) {
				t.Fatal("a Ping:", first, err)
			}
			if len(store.journal.Entries) != 0 || slot.count() != 0 {
				t.Fatal("asking left something")
			}
		})
	}
}

func TestAnOwnerWithoutSettingsAnswersForNoConnection(t *testing.T) {
	bare, _, _, _, _ := holding(t)
	for _, owner := range []*connector.ConnectionCheckOwner{nil, bare} {
		if got, err := owner.Current(ctx, connector.CurrentQuery{}); got != nil || !errors.Is(err, check.CheckUnreadable) {
			t.Fatal(got, err)
		}
	}
}
