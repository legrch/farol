package recovery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"testing"

	"github.com/legrch/farol/modules/chat/app/port"
	"github.com/legrch/farol/modules/chat/domain/handoff"
)

func preparedInput() port.PreparedEmptyInput {
	in := input()
	in.Interrupted = nil
	in.AccessDigest = [32]byte{1}
	in.Mutations = make([]port.ComputerSettledRecord, 2)
	s := &in.Selection
	s.HeadDigest, s.LifecycleDigest = [32]byte{2}, [32]byte{3}
	s.Current.BackendGeneration, s.Current.BuildID, s.Current.HostLifetimeID, s.Current.ChildLaunchID = "current", "build0", "host1", "child1"
	s.HostLifetimeID, s.ChildLaunchID = "host2", "child2"
	return port.PreparedEmptyInput{Original: in, PendingSHA: [32]byte{4}, OriginalSteps: 1}
}

type profiles struct{ valid bool }

func (p profiles) Valid(port.RecoveryProfile) bool { return p.valid }
func (profiles) ValidPath(string) bool             { return true }
func (profiles) Qualify(port.RecoveryProfile) (port.QualifiedRecoveryProfile, error) {
	return nil, errors.New("not qualified here")
}

func TestValidPrepared(t *testing.T) {
	validID := func(id string) bool { return id != "" }
	if !ValidPrepared(preparedInput(), validID, profiles{true}) {
		t.Fatal("valid selection refused")
	}
	if ValidPrepared(preparedInput(), validID, profiles{false}) {
		t.Fatal("invalid profile accepted")
	}
	for name, edit := range map[string]func(*port.PreparedEmptyInput){
		"operation":         func(in *port.PreparedEmptyInput) { in.Original.Selection.OperationID = "not-a-uuid" },
		"owner":             func(in *port.PreparedEmptyInput) { in.Original.OwnerID = "" },
		"current build":     func(in *port.PreparedEmptyInput) { in.Original.Selection.Current.BuildID = "" },
		"pending":           func(in *port.PreparedEmptyInput) { in.PendingSHA = [32]byte{} },
		"no steps":          func(in *port.PreparedEmptyInput) { in.OriginalSteps = 0 },
		"too many steps":    func(in *port.PreparedEmptyInput) { in.OriginalSteps = 1025 },
		"one mutation":      func(in *port.PreparedEmptyInput) { in.Original.Mutations = in.Original.Mutations[:1] },
		"access":            func(in *port.PreparedEmptyInput) { in.Original.AccessDigest = [32]byte{} },
		"head":              func(in *port.PreparedEmptyInput) { in.Original.Selection.HeadDigest = [32]byte{} },
		"lifecycle":         func(in *port.PreparedEmptyInput) { in.Original.Selection.LifecycleDigest = [32]byte{} },
		"other profile":     func(in *port.PreparedEmptyInput) { in.Original.Selection.Current.ProfileID = "p2" },
		"other parent":      func(in *port.PreparedEmptyInput) { in.Original.Selection.Current.ParentRoot.Inode = 9 },
		"other device":      func(in *port.PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.Device = 9 },
		"chat is parent":    func(in *port.PreparedEmptyInput) { s := &in.Original.Selection.Current; s.ChatRoot = s.ParentRoot },
		"other owner":       func(in *port.PreparedEmptyInput) { in.Original.Selection.Current.ChatRoot.OwnerUID = 0 },
		"next profile":      func(in *port.PreparedEmptyInput) { in.Original.Selection.Next.ProfileID = "p2" },
		"same generation":   func(in *port.PreparedEmptyInput) { in.Original.Selection.Next.BackendGeneration = "current" },
		"same host":         func(in *port.PreparedEmptyInput) { in.Original.Selection.HostLifetimeID = "host1" },
		"same child launch": func(in *port.PreparedEmptyInput) { in.Original.Selection.ChildLaunchID = "child1" },
	} {
		in := preparedInput()
		edit(&in)
		if ValidPrepared(in, validID, profiles{true}) {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestInspectPreparedRefusesBeforeAnyEffect(t *testing.T) {
	h := &harness{prepared: true}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	bad := preparedInput()
	bad.OriginalSteps = 0
	for name, c := range map[string]struct {
		ctx   context.Context
		in    port.PreparedEmptyInput
		visit func(port.PreparedEmptyInspection) error
	}{
		"cancelled": {cancelled, preparedInput(), func(port.PreparedEmptyInspection) error { return nil }},
		"invalid":   {context.Background(), bad, func(port.PreparedEmptyInspection) error { return nil }},
		"no visit":  {context.Background(), preparedInput(), nil},
	} {
		if result, err := h.service().InspectPrepared(c.ctx, InspectPreparedCommand{Input: c.in, Visit: c.visit}); err != handoff.Refused || result != nil {
			t.Fatalf("%s: InspectPrepared = %v, %v", name, result, err)
		}
	}
	requireEvents(t, h, nil)
}

// The first recheck refuses an unacknowledged head; the sequence up to it and
// the release order are the command's.
func TestInspectPreparedHoldsEveryClaimThroughTheFirstRecheck(t *testing.T) {
	h := &harness{prepared: true}
	result, err := h.service().InspectPrepared(context.Background(), InspectPreparedCommand{Input: preparedInput(), Visit: func(port.PreparedEmptyInspection) error { t.Fatal("visited"); return nil }})
	if result != nil || !errors.Is(err, handoff.Refused) {
		t.Fatalf("InspectPrepared = %v, %v", result, err)
	}
	requireEvents(t, h, sequence("qualify", "task", "access", "acknowledged", "results", "pending", "archived", "settled",
		"acknowledged verify", "results verify", "namespaces", "pending", "archived", "lifecycle inspect",
		"settled close", "results close", "acknowledged close", "access close", "task close", "profile close"))
}

func TestInspectPreparedRefusesTheOriginalChat(t *testing.T) {
	h := &harness{}
	_, err := h.service().InspectPrepared(context.Background(), InspectPreparedCommand{Input: preparedInput(), Visit: func(port.PreparedEmptyInspection) error { return nil }})
	if !errors.Is(err, handoff.Refused) {
		t.Fatal(err)
	}
	requireEvents(t, h, sequence("qualify", "profile close"))
}

func TestPreparedObservationRefusesAMissingHeadOrSnapshot(t *testing.T) {
	in := preparedInput()
	if v, err := PreparedObservation(in, newChatRoot, nil, &port.RecoveryLifecycleInspection{}, port.RecoveryResultsObservation{}, nil, nil, "observer"); err != handoff.Refused || v != (port.PreparedEmptyInspection{}) {
		t.Fatalf("missing head = %+v, %v", v, err)
	}
	if v, err := PreparedObservation(in, chatRoot, &port.HandoffHead{}, nil, port.RecoveryResultsObservation{}, nil, nil, "observer"); err != handoff.Refused || v != (port.PreparedEmptyInspection{}) {
		t.Fatalf("original chat = %+v, %v", v, err)
	}
}

func TestSameFilesIsDeepEqual(t *testing.T) {
	a := map[string]port.RecoveryFile{"x": {Inode: 1}}
	for name, c := range map[string]struct {
		a, b map[string]port.RecoveryFile
		want bool
	}{
		"same":        {a, map[string]port.RecoveryFile{"x": {Inode: 1}}, true},
		"both empty":  {map[string]port.RecoveryFile{}, map[string]port.RecoveryFile{}, true},
		"both nil":    {nil, nil, true},
		"nil, empty":  {nil, map[string]port.RecoveryFile{}, false},
		"other entry": {a, map[string]port.RecoveryFile{"x": {Inode: 2}}, false},
		"other name":  {a, map[string]port.RecoveryFile{"y": {Inode: 1}}, false},
		"extra":       {a, map[string]port.RecoveryFile{"x": {Inode: 1}, "y": {}}, false},
	} {
		if got := sameFiles(c.a, c.b); got != c.want {
			t.Errorf("%s: sameFiles = %v", name, got)
		}
	}
}

// The observation accepts a head only when its digest is that of these record
// bytes, and reports the digest of these archive bytes, names sorted.
func TestPreparedObservationHashInputBytes(t *testing.T) {
	const record, archive = `{"Version":1,"Stage":"HOST_ACKNOWLEDGED","Origin":"LIVE_OWNER_CALLBACK","Publication":{"Binding":{"ProfileID":"p1","BackendGeneration":"next","BuildID":"build","HostLifetimeID":"host2","ChildLaunchID":"child2","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":6,"OwnerUID":501}},"HandoffID":"0123abcd-4567-89ab-cdef-0123456789ab","ReceiptDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"Receipt":{"Write":{"Scope":{"ProfileID":"p1","BackendGeneration":"next"},"Root":{"Device":1,"Inode":6,"OwnerUID":501},"PreviousRevision":0,"Revision":1,"Turns":[]},"PublicationDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"ACK":{"Publication":{"Binding":{"ProfileID":"p1","BackendGeneration":"next","BuildID":"build","HostLifetimeID":"host2","ChildLaunchID":"child2","ParentRoot":{"Device":1,"Inode":2,"OwnerUID":501},"ChatRoot":{"Device":1,"Inode":6,"OwnerUID":501}},"HandoffID":"0123abcd-4567-89ab-cdef-0123456789ab","ReceiptDigest":[7,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}},"Terminal":null,"Consumption":null}`, `{"a":{"Device":0,"Inode":0,"Mode":0,"OwnerUID":0,"SHA256":[0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]},"b\u003c\u0026\u003e":{"Device":18446744073709551615,"Inode":2,"Mode":384,"OwnerUID":501,"SHA256":[255,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0,0]}}`
	in := preparedInput()
	s := in.Original.Selection
	root := port.JournalRoot{Device: newChatRoot.Device, Inode: newChatRoot.Inode, OwnerUID: newChatRoot.OwnerUID}
	binding := port.HandoffBinding{ProfileID: "p1", BackendGeneration: s.Next.BackendGeneration, BuildID: s.BuildID, HostLifetimeID: s.HostLifetimeID, ChildLaunchID: s.ChildLaunchID, ParentRoot: s.Current.ParentRoot, ChatRoot: root}
	publication := port.HandoffPublication{Binding: binding, HandoffID: s.OperationID, ReceiptDigest: [32]byte{7}}
	value := &port.HandoffRecord{Version: 1, Stage: port.HandoffAcknowledged, Origin: port.HandoffLiveOwner, Publication: publication,
		Receipt: port.RetirementReceipt{PublicationDigest: [32]byte{7}, Write: port.RetirementWrite{Scope: s.Next, Root: root, Revision: 1, Turns: []port.RetirementTurn{}}},
		ACK:     &port.HandoffACK{Publication: publication}}
	head := &port.HandoffHead{Record: value, Digest: sha256.Sum256([]byte(record)), EmptyRetirementChain: true}
	life := &port.RecoveryLifecycleInspection{Scope: s.Next, Root: root, Incarnations: []string{s.Next.BackendGeneration}, SnapshotDigest: [32]byte{7},
		Retirement: &port.RecoveryLifecycleRetirement{Revision: 1}}
	storage := root
	storage.Inode++
	results := port.RecoveryResultsObservation{Scope: s.Next, Root: root, StorageRoot: storage, ClaimDigest: [32]byte{1}}
	files := map[string]port.RecoveryFile{"b<&>": {Device: 18446744073709551615, Inode: 2, Mode: 0600, OwnerUID: 501, SHA256: [32]byte{255}}, "a": {}}
	got, err := PreparedObservation(in, newChatRoot, head, life, results, files, &harness{}, "observer")
	sum := sha256.Sum256([]byte(archive))
	if err != nil || got.ArchiveDigest != hex.EncodeToString(sum[:]) {
		a, _ := json.Marshal(value)
		b, _ := json.Marshal(files)
		t.Fatalf("changed bytes: PreparedRecord %s\nchanged bytes: PreparedArchive %s %v", a, b, err)
	}
}
