package access

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The real protected-state codec is exercised entirely in memory. No disk,
// native access repository, process, network or provider is opened by these tests.
func filePolicyState(t *testing.T, mode authority.FilePolicy) (Binding, state) {
	t.Helper()
	b := Binding{
		ProfileID:  "profile",
		OwnerID:    "owner",
		ComputerID: "computer",
	}
	now := time.UnixMilli(1800000000000)
	a := authority.Approval{
		OwnerID:    b.OwnerID,
		ComputerID: b.ComputerID,
		Generation: 7,
		FilePolicy: mode,
		Workspaces: []authority.ApprovedWorkspace{{
			WorkspaceID: "work",
			Root:        "/work",
			Access:      authority.WriteAccess,
			RootIdentity: authority.RootIdentity{
				Device: "1",
				Inode:  "2",
			},
		}},
		ExcludedPaths: []authority.Exclusion{{
			WorkspaceID: "work",
			Path:        "/work/private",
		}},
		Capabilities: []authority.Capability{authority.Read, authority.Write},
		Network:      authority.NoNetwork,
		Commands:     authority.NoCommands,
		ExpiresAt:    now.Add(time.Hour),
	}
	g, err := authority.Derive(a, authority.Admission{
		Identity: authority.Identity{
			OwnerID:   b.OwnerID,
			SessionID: "session",
			TaskID:    "task",
			TaskEpoch: 1,
		},
		AuthorityID:        "grant",
		ComputerID:         b.ComputerID,
		ComputerGeneration: a.Generation,
		Policy: authority.Policy{
			FilePolicy: mode,
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        "/work",
				Mode:        authority.Subtree,
				Access:      authority.WriteAccess,
			}},
			Capabilities: a.Capabilities,
			Network:      a.Network,
			Commands:     a.Commands,
			ExpiresAt:    now.Add(time.Minute),
		},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*g, authority.ParticipantAdmission{
		ParticipantID:     "main",
		Role:              authority.Main,
		MutationOwnership: authority.TaskOwnership,
	})
	if err != nil {
		t.Fatal(err)
	}
	child, err := authority.Delegate(*p, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{
		ParticipantID:     "child",
		Role:              authority.Critic,
		MutationOwnership: authority.NoOwnership,
	}})
	if err != nil {
		t.Fatal(err)
	}
	return b, state{
		Revision:     2,
		Generation:   a.Generation,
		SeenApproval: true,
		Approval:     &a,
		Participants: map[string]retainedParticipant{
			"main":  {Value: *p},
			"child": {Value: *child},
		},
	}
}

func TestFilePolicyPurePersistedRoundTrip(t *testing.T) {
	for _, mode := range []authority.FilePolicy{authority.LegacyProtectedFiles, authority.RootScopedFiles} {
		b, s := filePolicyState(t, mode)
		raw, err := encodeState(b, s)
		if err != nil {
			t.Fatal(err)
		}
		if got := bytes.Contains(raw, []byte(`"filePolicy"`)); got != (mode == authority.RootScopedFiles) {
			t.Fatal("unexpected stored mode presence")
		}
		restored, err := decodeState(b, raw)
		if err != nil {
			t.Fatal(err)
		}
		if restored.Approval.FilePolicy != mode || !authority.SameApprovalPolicy(*s.Approval, *restored.Approval) {
			t.Fatal("owner mode lost")
		}
		for id, p := range s.Participants {
			r := restored.Participants[id].Value
			if r.Grant.FilePolicy != mode || !authority.SameParticipantCeiling(p.Value, r) {
				t.Fatal("participant mode or restrictions lost")
			}
		}
		again, err := encodeState(b, restored)
		if err != nil || !bytes.Equal(raw, again) {
			t.Fatal("roundtrip changed canonical state")
		}
	}
}

func TestFilePolicyPureRestoreCannotChangeDelegatedMode(t *testing.T) {
	b, s := filePolicyState(t, authority.RootScopedFiles)
	child := s.Participants["child"]
	child.Value.Grant.FilePolicy = authority.LegacyProtectedFiles
	s.Participants["child"] = child
	raw, err := encodeState(b, s)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := decodeState(b, raw); err == nil {
		t.Fatal("restored incomparable child mode")
	}
}

func TestFilePolicyPurePersistedOwnerTransitionDoesNotUpgradeGrant(t *testing.T) {
	b, s := filePolicyState(t, authority.LegacyProtectedFiles)
	s.Approval.FilePolicy = authority.RootScopedFiles
	s.Approval.Generation++
	s.Generation = s.Approval.Generation
	raw, err := encodeState(b, s)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := decodeState(b, raw)
	if err != nil {
		t.Fatal(err)
	}
	p := restored.Participants["main"].Value
	if p.Grant.FilePolicy != authority.LegacyProtectedFiles {
		t.Fatal("retained legacy grant upgraded")
	}
	op := authority.Action{
		Identity: p.Grant.Identity,
		Operation: authority.Operation{
			Kind:        authority.Write,
			WorkspaceID: "work",
			Path:        "/work/readme",
			Write:       true,
		},
	}
	if err := authority.AuthorizeComputer(p, *restored.Approval, op, time.UnixMilli(1800000000000)); err == nil {
		t.Fatal("old effect survived policy/generation transition")
	}
}

// Independent synthetic schema-1 bytes, not encodeState-generated inputs.
// These tests exercise only the codec/domain; no store or native host is opened.
const bridgeApproval = `{"ownerId":"owner","computerId":"computer","generation":"8","workspaces":[],"excludedPaths":[],"capabilities":null,"network":"none","commands":"none","expiresAt":1800000060000}`
const bridgePolicy = `{"workspaces":[],"excludedPaths":[],"capabilities":null,"network":"none","commands":"none","expiresAt":1800000060000}`
const bridgeOldApproval = `{"ownerId":"owner","computerId":"computer","generation":"7","workspaces":[{"workspaceId":"work","root":"/work","access":"read","rootIdentity":{"device":"1","inode":"2"},"gitHistoryApproved":false,"shellVerified":false}],"excludedPaths":[],"capabilities":["workspace.read"],"network":"none","commands":"none","expiresAt":1800000060000}`
const bridgeOldPolicy = `{"workspaces":[{"workspaceId":"work","root":"/work","mode":"subtree","paths":[],"access":"read","restrictionSource":""}],"excludedPaths":[],"capabilities":["workspace.read"],"network":"none","commands":"none","expiresAt":1800000060000}`

func bridgeParticipant(id, parent, generation, policy string, revoked bool) string {
	flag := "false"
	if revoked {
		flag = "true"
	}
	return `{"participantId":"` + id + `","parentParticipantId":"` + parent + `","role":"main","mutationOwnership":"none","authorityId":"grant","ownerId":"owner","sessionId":"session","taskId":"task","taskEpoch":"9007199254740993","computerId":"computer","computerGeneration":"` + generation + `","policy":` + policy + `,"revoked":` + flag + `}`
}
func bridgeDocument(approval, generation, participants string) []byte {
	return []byte(`{"schema":1,"profileId":"profile","ownerId":"owner","computerId":"computer","revision":"18446744073709551615","generation":"` + generation + `","seenApproval":true,"approval":` + approval + `,"participants":{` + participants + `}}` + "\n")
}
func bridgeFuture() []byte {
	return bridgeDocument(bridgeApproval, "8", `"child":`+bridgeParticipant("child", "main", "8", bridgePolicy, false)+`,"main":`+bridgeParticipant("main", "", "8", bridgePolicy, false)+`,"old":`+bridgeParticipant("old", "", "7", bridgeOldPolicy, true))
}
func TestReaderBridgeCurrentAndFutureExactRoundTrip(t *testing.T) {
	old := `"old":` + bridgeParticipant("old", "", "7", bridgeOldPolicy, true)
	for name, raw := range map[string][]byte{
		"future root-scoped files":             bytes.ReplaceAll(bytes.Replace(bridgeFuture(), []byte(`"approval":{"ownerId"`), []byte(`"approval":{"filePolicy":"approved-roots-v1","ownerId"`), 1), []byte(`"policy":{"workspaces":[]`), []byte(`"policy":{"filePolicy":"approved-roots-v1","workspaces":[]`)),
		"expired future":                       bytes.ReplaceAll(bridgeFuture(), []byte(`1800000060000`), []byte(`1700000060000`)),
		"future with later workspace approval": bridgeDocument(strings.Replace(bridgeOldApproval, `"generation":"7"`, `"generation":"9"`, 1), "9", `"main":`+bridgeParticipant("main", "", "8", bridgePolicy, false)+`,`+old),
		"current":                              bridgeDocument(bridgeOldApproval, "7", old),
		"future":                               bridgeFuture(),
		"future explicit empty capabilities":   bytes.ReplaceAll(bridgeFuture(), []byte(`"capabilities":null`), []byte(`"capabilities":[]`)),
		"revoked approval":                     bridgeDocument("null", "8", `"main":`+bridgeParticipant("main", "", "8", bridgePolicy, true)+`,`+old),
	} {
		t.Run(name, func(t *testing.T) {
			b := Binding{"profile", "owner", "computer"}
			s, err := decodeState(b, raw)
			if err != nil {
				t.Fatal(err)
			}
			if s.Revision != ^uint64(0) || s.Participants["old"].Value.Grant.TaskEpoch != 9007199254740993 || !s.Participants["old"].Revoked {
				t.Fatal("lost counters or revocation")
			}
			again, err := encodeState(b, s)
			if err != nil || !bytes.Equal(raw, again) {
				t.Fatalf("bytes changed: %v\n%s", err, again)
			}
			if s.Approval == nil {
				return
			}
			for _, retained := range s.Participants {
				for _, kind := range []authority.Capability{authority.List, authority.Read, authority.Search, authority.Verify, authority.Write, authority.Shell, authority.NetworkUse} {
					p := retained.Value
					err := authority.AuthorizeComputer(p, *s.Approval, authority.Action{
						Identity: p.Grant.Identity,
						Operation: authority.Operation{
							Kind:        kind,
							WorkspaceID: "work",
							Path:        "/work/file",
							Write:       kind == authority.Write,
						},
					}, time.UnixMilli(1800000000000))
					// Current fixture's only participant is retained and revoked.
					// The future owner generation also defeats its old grant.
					if err == nil && name != "current" {
						t.Fatalf("future restore permitted %s", kind)
					}
				}
			}
		})
	}
}
func TestReaderBridgeRejectsMalformedNoAccessSnapshots(t *testing.T) {
	raw := string(bridgeFuture())
	for name, changed := range map[string]string{
		"capability":             strings.Replace(raw, `"capabilities":null`, `"capabilities":["workspace.read"]`, 1),
		"participant capability": strings.ReplaceAll(raw, `"capabilities":null`, `"capabilities":["workspace.read"]`),
		"network":                strings.Replace(raw, `"network":"none"`, `"network":"approved"`, 1),
		"commands":               strings.Replace(raw, `"commands":"none"`, `"commands":"workspace"`, 1),
		"exclusion":              strings.Replace(raw, `"excludedPaths":[]`, `"excludedPaths":[{"workspaceId":"work","path":"/work","restrictionSource":""}]`, 1),
		"generation zero":        strings.ReplaceAll(raw, `"generation":"8"`, `"generation":"0"`),
		"identity":               strings.Replace(raw, `"ownerId":"owner"`, `"ownerId":"other"`, 1),
		"participant ownership":  strings.Replace(raw, `"mutationOwnership":"none"`, `"mutationOwnership":"task"`, 1),
		"revoked parent":         strings.ReplaceAll(raw, `"main":`+bridgeParticipant("main", "", "8", bridgePolicy, false), `"main":`+bridgeParticipant("main", "", "8", bridgePolicy, true)),
		"missing":                strings.Replace(raw, `"workspaces":[],`, "", 1),
		"null workspaces":        strings.Replace(raw, `"workspaces":[]`, `"workspaces":null`, 1),
		"unknown":                strings.Replace(raw, `"schema":1`, `"schema":1,"unknown":true`, 1),
		"trailing":               raw + "{}",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodeState(Binding{"profile", "owner", "computer"}, []byte(changed)); err == nil {
				t.Fatal("malformed future state accepted")
			}
		})
	}
}

func TestFullWithoutFoldersRoundTrip(t *testing.T) {
	full := strings.NewReplacer(`"capabilities":null`, `"capabilities":["workspace.shell"]`, `"commands":"none"`, `"commands":"full"`, `"network":"none"`, `"network":"approved"`)
	approval, policy := full.Replace(bridgeApproval), full.Replace(bridgePolicy)
	raw := bridgeDocument(approval, "8", `"main":`+bridgeParticipant("main", "", "8", policy, false))
	b := Binding{"profile", "owner", "computer"}
	s, err := decodeState(b, raw)
	if err != nil {
		t.Fatal(err)
	}
	again, err := encodeState(b, s)
	if err != nil || !bytes.Equal(again, raw) || !s.Approval.WithoutFolders() {
		t.Fatal(err, string(again))
	}
}

// predecessorAcceptsState encodes how the retained predecessor image (0.5.24,
// main 9de07bcf) opens computer-access.json while it opens the Computer Store.
// It is this tree's decodeState plus that commit's literal bounds (1 MiB file,
// 256 participants). The reader is in disk.go (the bytes), document.go (the
// document's fields), state.go (decodeState) and verify.go with
// domain/authority (the checks), so it stands for that image only while those
// accept no document that 0.5.24 refused. A refusal fails the predecessor's
// whole Store constructor.
func predecessorAcceptsState(root string, b Binding) error {
	info, err := os.Lstat(filepath.Join(root, stateName))
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 || info.Size() < 1 || info.Size() > 1024*1024 {
		return errors.New("state file refused")
	}
	raw, err := os.ReadFile(filepath.Join(root, stateName))
	if err != nil {
		return err
	}
	var d document
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&d) != nil || d.Schema != 1 || d.Participants == nil || len(d.Participants) > 256 {
		return errors.New("schema or participant bound refused")
	}
	_, err = decodeState(b, raw)
	return err
}

// laterReleaseSnapshot writes the canonical schema-1 snapshot a later release
// may produce once its write bound is lifted: the same encoding, more
// participants than this build writes. It replaces the closed Store's bytes.
func laterReleaseSnapshot(t *testing.T, f stateFixture, participants int) []byte {
	t.Helper()
	s := state{
		Revision:     9,
		Generation:   f.approval.Generation,
		SeenApproval: true,
		Approval:     &f.approval,
		Participants: map[string]retainedParticipant{},
	}
	for i := range participants {
		admission := f.admission
		admission.AuthorityID = fmt.Sprintf("authority-%d", i)
		g, err := authority.Derive(f.approval, admission, f.clock.Now())
		if err != nil {
			t.Fatal(err)
		}
		p, err := authority.Create(*g, authority.ParticipantAdmission{
			ParticipantID:     fmt.Sprintf("participant-%d", i),
			Role:              authority.Main,
			MutationOwnership: authority.NoOwnership,
		})
		if err != nil {
			t.Fatal(err)
		}
		s.Participants[p.ParticipantID] = retainedParticipant{
			Value:   *p,
			Revoked: i%2 == 0,
		}
	}
	raw, err := json.Marshal(stateDocument(testBinding, s))
	if err != nil {
		t.Fatal(err)
	}
	raw = append(raw, '\n')
	if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestRestoreRejectsInflatedOrBrokenDelegation(t *testing.T) {
	f := fixtureState(t)
	approve(t, f)
	admit(t, f)
	_, err := seedChild(context.Background(), f.store, "main", authority.Delegation{
		ParticipantAdmission: authority.ParticipantAdmission{
			ParticipantID:     "child",
			Role:              authority.Critic,
			MutationOwnership: authority.NoOwnership,
		},
		Narrowing: &authority.Narrowing{
			Workspaces: []authority.Scope{{
				WorkspaceID: "work",
				Root:        f.workspace,
				Mode:        authority.Exact,
				Paths:       []string{f.workspace + "/README.md"},
				Access:      authority.ReadAccess,
			}},
			Capabilities: []authority.Capability{authority.Read},
			Network:      authority.NoNetwork,
			Commands:     authority.NoCommands,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.store.Close()
	for _, kind := range []string{"scope", "capability", "expiry", "generation", "missing-parent", "cycle", "revoked-parent", "exclusion"} {
		t.Run(kind, func(t *testing.T) {
			n := f.store.current
			n.Participants = map[string]retainedParticipant{}
			for id, v := range f.store.current.Participants {
				n.Participants[id] = retainedParticipant{
					Value:   participant(v.Value),
					Revoked: v.Revoked,
				}
			}
			child := n.Participants["child"]
			switch kind {
			case "scope":
				child.Value.Grant.Workspaces[0].Root = f.home
				child.Value.Grant.Workspaces[0].Paths = []string{f.home + "/README.md"}
			case "capability":
				child.Value.Grant.Capabilities = append(child.Value.Grant.Capabilities, authority.Shell)
			case "expiry":
				child.Value.Grant.ExpiresAt = child.Value.Grant.ExpiresAt.Add(time.Hour)
			case "generation":
				child.Value.Grant.ComputerGeneration++
			case "missing-parent":
				child.Value.ParentParticipantID = "absent"
			case "cycle":
				parent := n.Participants["main"]
				parent.Value.ParentParticipantID = "child"
				n.Participants["main"] = parent
			case "revoked-parent":
				parent := n.Participants["main"]
				parent.Revoked = true
				n.Participants["main"] = parent
			case "exclusion":
				parent := n.Participants["main"]
				parent.Value.Grant.ExcludedPaths = []authority.Exclusion{{
					WorkspaceID:       "work",
					Path:              f.workspace + "/README.md",
					RestrictionSource: authority.TaskGrantSource,
				}}
				n.Participants["main"] = parent
			}
			n.Participants["child"] = child
			raw, err := encodeState(testBinding, n)
			if err != nil {
				t.Fatal(err)
			}
			if err = os.WriteFile(filepath.Join(f.root, stateName), raw, 0600); err != nil {
				t.Fatal(err)
			}
			s, err := Open(f.root, testBinding, f.clock)
			if s != nil {
				s.Close()
				t.Fatal("restore widened delegated authority")
			}
			failCode(t, err, "COMPUTER_AUTHORITY_STORE_UNAVAILABLE")
		})
	}
}
