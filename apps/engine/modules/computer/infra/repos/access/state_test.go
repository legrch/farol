package access

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

// The real protected-state codec is exercised entirely in memory. No disk,
// native access repository, process, network or provider is opened by these tests.
func filePolicyState(t *testing.T, mode authority.FilePolicy) (Binding, state) {
	t.Helper()
	b := Binding{ProfileID: "profile", OwnerID: "owner", ComputerID: "computer"}
	now := time.UnixMilli(1800000000000)
	a := authority.Approval{OwnerID: b.OwnerID, ComputerID: b.ComputerID, Generation: 7, FilePolicy: mode, Workspaces: []authority.ApprovedWorkspace{{WorkspaceID: "work", Root: "/work", Access: authority.WriteAccess, RootIdentity: authority.RootIdentity{Device: "1", Inode: "2"}}}, ExcludedPaths: []authority.Exclusion{{WorkspaceID: "work", Path: "/work/private"}}, Capabilities: []authority.Capability{authority.Read, authority.Write}, Network: authority.NoNetwork, Commands: authority.NoCommands, ExpiresAt: now.Add(time.Hour)}
	g, err := authority.Derive(a, authority.Admission{Identity: authority.Identity{OwnerID: b.OwnerID, SessionID: "session", TaskID: "task", TaskEpoch: 1}, AuthorityID: "grant", ComputerID: b.ComputerID, ComputerGeneration: a.Generation, Policy: authority.Policy{FilePolicy: mode, Workspaces: []authority.Scope{{WorkspaceID: "work", Root: "/work", Mode: authority.Subtree, Access: authority.WriteAccess}}, Capabilities: a.Capabilities, Network: a.Network, Commands: a.Commands, ExpiresAt: now.Add(time.Minute)}}, now)
	if err != nil {
		t.Fatal(err)
	}
	p, err := authority.Create(*g, authority.ParticipantAdmission{ParticipantID: "main", Role: authority.Main, MutationOwnership: authority.TaskOwnership})
	if err != nil {
		t.Fatal(err)
	}
	child, err := authority.Delegate(*p, authority.Delegation{ParticipantAdmission: authority.ParticipantAdmission{ParticipantID: "child", Role: authority.Critic, MutationOwnership: authority.NoOwnership}})
	if err != nil {
		t.Fatal(err)
	}
	return b, state{Revision: 2, Generation: a.Generation, SeenApproval: true, Approval: &a, Participants: map[string]retainedParticipant{"main": {Value: *p}, "child": {Value: *child}}}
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

func TestFilePolicyPureLegacyMissingAndEmptyCompatible(t *testing.T) {
	b, s := filePolicyState(t, authority.LegacyProtectedFiles)
	for _, ownerEmpty := range []bool{false, true} {
		for _, taskEmpty := range []bool{false, true} {
			d := stateDocument(b, s)
			empty := authority.LegacyProtectedFiles
			if ownerEmpty {
				d.Approval.FilePolicy = &empty
			}
			if taskEmpty {
				for id, v := range d.Participants {
					v.Policy.FilePolicy = &empty
					d.Participants[id] = v
				}
			}
			raw, err := encodeDocument(d)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := decodeState(b, raw)
			if err != nil || restored.Approval.FilePolicy != authority.LegacyProtectedFiles || restored.Participants["main"].Value.Grant.FilePolicy != authority.LegacyProtectedFiles {
				t.Fatalf("legacy compatibility: %v", err)
			}
		}
	}
}

func TestFilePolicyPureUnknownAndMalformedStateRefuses(t *testing.T) {
	b, s := filePolicyState(t, authority.RootScopedFiles)
	for _, where := range []string{"approval", "main", "child"} {
		d := stateDocument(b, s)
		unknown := authority.FilePolicy("unknown")
		if where == "approval" {
			d.Approval.FilePolicy = &unknown
		} else {
			v := d.Participants[where]
			v.Policy.FilePolicy = &unknown
			d.Participants[where] = v
		}
		raw, err := encodeDocument(d)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := decodeState(b, raw); err == nil {
			t.Fatalf("accepted unknown %s mode", where)
		}
	}
	raw, _ := encodeState(b, s)
	for _, malformed := range [][]byte{
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":null`), 1),
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":7`), 1),
		bytes.Replace(raw, []byte(`"filePolicy":"approved-roots-v1"`), []byte(`"filePolicy":"approved-roots-v1","filePolicy":"approved-roots-v1"`), 1),
		bytes.Replace(raw, []byte(`"filePolicy"`), []byte(`"FilePolicy"`), 1),
		bytes.Replace(raw, []byte(`"network":"none",`), nil, 1),
		append(bytes.Clone(raw), []byte("{}")...),
	} {
		if _, err := decodeState(b, malformed); err == nil {
			t.Fatal("malformed stored policy became trusted")
		}
	}
	s.Approval.FilePolicy = "unknown"
	if validApproval(*s.Approval, b) {
		t.Fatal("unknown owner ingress")
	}
	p := s.Participants["main"].Value.Grant.Policy
	p.FilePolicy = "unknown"
	if validPolicy(p) {
		t.Fatal("unknown participant ingress")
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
	op := authority.Action{Identity: p.Grant.Identity, Operation: authority.Operation{Kind: authority.Write, WorkspaceID: "work", Path: "/work/readme", Write: true}}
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
					err := authority.AuthorizeComputer(p, *s.Approval, authority.Action{Identity: p.Grant.Identity, Operation: authority.Operation{Kind: kind, WorkspaceID: "work", Path: "/work/file", Write: kind == authority.Write}}, time.UnixMilli(1800000000000))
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
