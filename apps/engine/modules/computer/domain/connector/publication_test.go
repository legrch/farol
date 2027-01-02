package connector

import (
	"errors"
	"reflect"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestAfterPublicationNeverLeavesARefusal(t *testing.T) {
	if AfterPublication(nil) != nil {
		t.Fatal("nil became an error")
	}
	cancelled := authority.Fail("WORKSPACE_REQUEST_CANCELLED", "connector-owner")
	err := AfterPublication(cancelled)
	var first *domain.AuthorityFailure
	if failure.Of(err) != failure.Unknown || !errors.Is(err, cancelled) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" || first.Source != "connector-owner" {
		t.Fatal("refusal after publication stayed a refusal", err)
	}
	own := failure.New(failure.Unknown, "FIXTURE_OWN_UNKNOWN")
	if AfterPublication(own) != error(own) {
		t.Fatal("an error that already says unknown was replaced")
	}
	if failure.Of(AfterPublication(errors.New("unclassified"))) != failure.Unknown {
		t.Fatal("unclassified error stayed classifiable")
	}
}

func TestUnconfirmedKeepsItsCauseAndIsUnknown(t *testing.T) {
	refused := authority.Fail("COMPUTER_AUTHORITY_STORE_UNAVAILABLE", "connector-owner")
	err := Unconfirmed(refused)
	var first *domain.AuthorityFailure
	if failure.Of(err) != failure.Unknown || !errors.Is(err, refused) || !errors.As(err, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("unconfirmed publication", err)
	}
	if bare := Unconfirmed(nil); failure.Of(bare) != failure.Unknown || !errors.As(bare, &first) || first.Code != "COMPUTER_CONNECTOR_PUBLICATION_UNKNOWN" {
		t.Fatal("unconfirmed publication without a cause", bare)
	}
}

func TestParseGenerationAcceptsOnlyPositiveDecimal(t *testing.T) {
	for text, want := range map[string]uint64{
		"1":                    1,
		"9007199254740993":     9007199254740993,
		"18446744073709551615": 18446744073709551615,
	} {
		if got, ok := ParseGeneration(text); !ok || got != want {
			t.Fatal(text, got, ok)
		}
	}
	for _, text := range []string{"", "0", "-1", "+1", "1.0", "x", "18446744073709551616"} {
		if _, ok := ParseGeneration(text); ok {
			t.Fatal("accepted", text)
		}
	}
}

func TestPublicationFenceReadsDecimalOrZero(t *testing.T) {
	for text, want := range map[string]uint64{
		"7":                    7,
		"0":                    0,
		"":                     0,
		"x":                    0,
		"18446744073709551616": 18446744073709551615,
	} {
		if got := PublicationFence(identity.Publication{Fence: text}); got != want {
			t.Fatal(text, got)
		}
	}
}

func TestLaunchPolicyFollowsTheComposedProducers(t *testing.T) {
	expires := time.UnixMilli(1900000000000)
	exclusion := []authority.Exclusion{{WorkspaceID: "work", Path: "secret"}}
	approval := authority.Approval{
		OwnerID:    "owner",
		ComputerID: "computer",
		Generation: 3,
		FilePolicy: "files",
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/w",
			Access:      authority.WriteAccess,
		}, {
			WorkspaceID: "docs",
			Root:        "/d",
			Access:      authority.ReadAccess,
		}},
		ExcludedPaths: exclusion,
		Capabilities:  []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell, authority.NetworkUse},
		Network:       authority.ApprovedNetwork,
		Commands:      authority.WorkspaceCommands,
		ExpiresAt:     expires,
	}
	scopes := func(first authority.Access) []authority.Scope {
		return []authority.Scope{{
			WorkspaceID: "work",
			Root:        "/w",
			Mode:        authority.Subtree,
			Access:      first,
		}, {
			WorkspaceID: "docs",
			Root:        "/d",
			Mode:        authority.Subtree,
			Access:      authority.ReadAccess,
		}}
	}
	readOnly := []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify}
	for _, test := range []struct {
		name         string
		write        bool
		shell        bool
		access       authority.Access
		capabilities []authority.Capability
		commands     authority.Commands
		ownership    authority.Ownership
	}{
		{"read only", false, false, authority.ReadAccess, readOnly, authority.NoCommands, authority.NoOwnership},
		{"write", true, false, authority.WriteAccess, append(readOnly[:4:4], authority.Write), authority.NoCommands, authority.TaskOwnership},
		{"write and shell", true, true, authority.WriteAccess, append(readOnly[:4:4], authority.Write, authority.Shell), authority.WorkspaceCommands, authority.TaskOwnership},
	} {
		policy, ownership := LaunchPolicy(approval, test.write, test.shell)
		want := authority.Policy{
			FilePolicy:    "files",
			Workspaces:    scopes(test.access),
			ExcludedPaths: exclusion,
			Capabilities:  test.capabilities,
			Network:       authority.NoNetwork,
			Commands:      test.commands,
			ExpiresAt:     expires,
		}
		if !reflect.DeepEqual(policy, want) || ownership != test.ownership {
			t.Fatalf("%s: %+v %s", test.name, policy, ownership)
		}
	}
	policy, ownership := LaunchPolicy(authority.Approval{
		Capabilities: []authority.Capability{authority.Write},
		ExpiresAt:    expires,
	}, false, false)
	if len(policy.Capabilities) != 0 || ownership != authority.NoOwnership || policy.Commands != authority.NoCommands {
		t.Fatal("write without the composed owner", policy, ownership)
	}
	policy, _ = LaunchPolicy(approval, true, false)
	policy.ExcludedPaths[0].Path = "changed"
	if approval.ExcludedPaths[0].Path != "secret" {
		t.Fatal("the policy shares the approval's exclusions")
	}
}

func TestFullLaunchNeedsOnlyTheSharedWriter(t *testing.T) {
	a := authority.Approval{
		Commands:     authority.FullCommands,
		Network:      authority.ApprovedNetwork,
		Capabilities: []authority.Capability{authority.Shell},
	}
	for _, pair := range [][2]bool{{false, false}, {true, false}, {false, true}, {true, true}} {
		p, owner := LaunchPolicy(a, pair[0], pair[1])
		if pair[0] {
			if p.Commands != authority.FullCommands || p.Network != authority.ApprovedNetwork || owner != authority.TaskOwnership {
				t.Fatal(p, owner)
			}
		} else if !p.NoAccess() || owner != authority.NoOwnership {
			t.Fatal(p, owner)
		}
	}
}

func TestConnectionIdentityUsesClientGenerationAndProfile(t *testing.T) {
	host := Host{
		Client:              identity.ChatGPT,
		ProfileID:           "profile",
		ConnectorGeneration: 2,
	}
	id := host.ConnectionID()
	if id != "544c38d0a8f6bed9eefa07aa7e3652173a2b39df931201dd25cd84d68fa22289" {
		t.Fatal("the original connection changed", id)
	}
	local := host
	local.Client = identity.ClaudeLocal
	if local.ConnectionID() != "7a1adcb44c5db7476e71ff6133598ecb3f29aa6cf336df976df2184f92a6dad8" || local.ConnectionID() == id {
		t.Fatal("local client did not get its own connection")
	}
	for _, client := range []identity.Client{"", "unknown"} {
		other := host
		other.Client = client
		if got := other.ConnectionID(); got != "" {
			t.Fatal(client, got)
		}
	}
	host.RuntimeID, host.LaunchDigest, host.BackendGeneration = "new", "other", "later"
	if !ValidDigest(id) || host.ConnectionID() != id {
		t.Fatal("runtime affected connection identity")
	}
	host.ConnectorGeneration++
	if host.ConnectionID() == id {
		t.Fatal("generation reused identity")
	}
	host.ConnectorGeneration--
	host.ProfileID = "another"
	if host.ConnectionID() == id || (Host{}).ConnectionID() != "" {
		t.Fatal("profile not bound")
	}
}
