package authority

import (
	"testing"
	"time"
)

func TestActionBoundariesAndCurrentRevocation(t *testing.T) {
	cases := []struct {
		name, code, source string
		change             func(*Participant, *Approval, *Action)
	}{
		{"owner", "AUTHORITY_OWNER_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.OwnerID = "foreign" }},
		{"session", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.SessionID = "foreign" }},
		{"task", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.TaskID = "foreign" }},
		{"epoch", "AUTHORITY_TASK_MISMATCH", "task-grant", func(p *Participant, a *Approval, x *Action) { x.TaskEpoch++ }},
		{"policy owner", "AUTHORITY_OWNER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.OwnerID = "foreign" }},
		{"computer", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.ComputerID = "foreign" }},
		{"computer generation", "AUTHORITY_COMPUTER_MISMATCH", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Generation++ }},
		{"grant expiration", "AUTHORITY_EXPIRED", "task-grant", func(p *Participant, a *Approval, x *Action) { p.Grant.ExpiresAt = now.Add(-time.Second) }},
		{"approval expiration", "AUTHORITY_EXPIRED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.ExpiresAt = now.Add(-time.Second) }},
		{"revoked capability", "AUTHORITY_CAPABILITY_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Capabilities = nil }},
		{"revoked root", "AUTHORITY_PATH_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Workspaces = nil }},
		{"revoked network", "AUTHORITY_NETWORK_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) { a.Network = NoNetwork; x.Operation.Kind = NetworkUse }},
		{"task network", "AUTHORITY_NETWORK_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) {
			p.Grant.Network = NoNetwork
			x.Operation.Kind = NetworkUse
		}},
		{"verification commands", "AUTHORITY_COMMAND_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) { p.Grant.Commands = NoCommands; x.Operation.Kind = Verify }},
		{"shell commands", "AUTHORITY_COMMAND_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) {
			a.Commands = VerificationCommands
			x.Operation.Kind = Shell
		}},
		{"write ownership", "AUTHORITY_MUTATION_OWNERSHIP_DENIED", "role", func(p *Participant, a *Approval, x *Action) {
			p.MutationOwnership = NoOwnership
			x.Operation.Kind = Write
		}},
		{"shell ownership", "AUTHORITY_MUTATION_OWNERSHIP_DENIED", "role", func(p *Participant, a *Approval, x *Action) {
			p.MutationOwnership = NoOwnership
			x.Operation.Kind = Shell
			x.Operation.Write = true
		}},
		{"write access", "AUTHORITY_PATH_DENIED", "task-grant", func(p *Participant, a *Approval, x *Action) {
			p.Grant.Workspaces[0].Access = ReadAccess
			x.Operation.Kind = Write
		}},
		{"policy exclusion", "AUTHORITY_PATH_DENIED", "computer-policy", func(p *Participant, a *Approval, x *Action) {
			a.ExcludedPaths = []Exclusion{{WorkspaceID: "work", Path: "/work/private"}}
			x.Operation.Path = "/work/PRIVATE/a"
		}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			a, _, p := fixtures(t)
			x := action(p, Read, "/work/a")
			test.change(&p, &a, &x)
			failure(t, AuthorizeComputer(p, a, x, now), test.code, test.source)
		})
	}
	a, _, p := fixtures(t)
	if err := AuthorizeComputer(p, a, action(p, Read, "/work/unknown-related"), p.Grant.ExpiresAt); err != nil {
		t.Fatalf("expiry boundary should remain inclusive: %v", err)
	}
	host := NativeHost{OwnerID: p.Grant.OwnerID, TaskID: p.Grant.TaskID, TaskEpoch: p.Grant.TaskEpoch, Policy: clonePolicy(p.Grant.Policy)}
	host.Capabilities = []Capability{Read}
	failure(t, AuthorizeNativeHost(p, host, action(p, Write, "/work/a"), now), "AUTHORITY_CAPABILITY_DENIED", "native-host")
	host.TaskEpoch++
	failure(t, AuthorizeNativeHost(p, host, action(p, Read, "/work/a"), now), "AUTHORITY_TASK_MISMATCH", "native-host")
}
