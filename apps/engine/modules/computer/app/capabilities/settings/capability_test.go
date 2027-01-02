package settings

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"testing"
	"time"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	repoport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/repo"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/access"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/journal"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// commanding asks the owner what the owner of the authority asks of it for one
// command.
type commanding struct {
	*Capability
}

func (c commanding) Applied(change authority.Change) (func(context.Context) (connector.Recorded, error), error) {
	owned, err := request.Owned(change, c.deps.BuildID)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context) (connector.Recorded, error) { return c.Record(ctx, owned), nil }, nil
}

func (c commanding) Announced(change authority.Change) func(context.Context) func(bool) string {
	owned, err := request.Owned(change, c.deps.BuildID)
	if err != nil {
		return func(context.Context) func(bool) string { return func(bool) string { return "" } }
	}
	return func(ctx context.Context) func(bool) string { return c.Announce(ctx, owned) }
}

// byHisCommand is the context of the owner's own write.
func byHisCommand(ctx context.Context) context.Context {
	return context.WithValue(ctx, capabilityport.ByOwner{}, true)
}

// The owner of the authority has a change of the document made once, and is told
// what the document's owner said of it.
func TestAnAppliedChangeAnswersAsItsOwnerDid(t *testing.T) {
	s, w := open(t, verified(t))
	changes := commanding{s}
	revision := uint64(1)
	apply, err := changes.Applied(authority.Change{
		Kind:     "rename",
		Revision: &revision,
		Input:    []byte(`{"name":"Desk"}`),
	})
	if err != nil || w.order() != "" {
		t.Fatal("asked before it was admitted", err)
	}
	got, err := apply(t.Context())
	if err != nil || got.Status != connector.RecordDone || got.Document.Text("computer.name") != "Desk" {
		t.Fatal(got, err)
	}
	// The same revision is gone.
	if got, err = apply(t.Context()); err != nil || got.Status != connector.RecordRefused || got.Code == "" {
		t.Fatal(got, err)
	}
	apply, err = changes.Applied(authority.Change{
		Kind:  "rename",
		Input: []byte(`{"name":"Other"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	w.submit = errPort
	if got, err := apply(t.Context()); err != nil || got.Status != connector.RecordUnknown || got.Code != "SETTINGS_WRITE_FAILED" {
		t.Fatal(got, err)
	}
	for _, odd := range []authority.Change{
		{Kind: "rename", Input: []byte(`{"name":""}`)}, {Kind: "none", Input: []byte(`{}`)},
		{Kind: "recordCredential", Input: []byte(`{"credential":"stored"}`)},
	} {
		if apply, err := changes.Applied(odd); err == nil || apply != nil {
			t.Error(odd.Kind, "is read as a change of the authority")
		}
	}
}

func TestWithdrawalSurvivesRestart(t *testing.T) {
	before := verified(t).With("computer.commands", "none")
	choice := access.Request{
		WorkspaceID:         folderID,
		FolderIDs:           []string{folderID},
		BuildID:             "build",
		Credential:          "missing",
		Generation:          before.Count("computer.generation"),
		ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
		PreviousCommands:    before.Text("computer.commands"),
		CommandGeneration:   new(before.Count("computer.commandGeneration")),
	}
	for _, level := range []string{"full", "workspace"} {
		choice.Commands = level
		if _, state := access.New(choice, "build", before, false); state != "" {
			t.Fatal(level, state)
		}
	}
	s, w := open(t, before)
	off := authority.Change{
		Kind:       "commands",
		ReduceOnly: true,
		Input:      []byte(`{"commands":"none"}`),
	}
	apply, err := (commanding{s}).Applied(off)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := apply(asOwner(t.Context())); err != nil || got.Status != connector.RecordDone {
		t.Fatal(got, err)
	}
	restarted, saved := open(t, w.file)
	for _, level := range []string{"full", "workspace"} {
		choice.Commands = level
		if _, state := access.New(choice, "build", saved.file, false); state != "changed" {
			t.Fatal(level, state)
		}
		// A step already dispatched by the old guide meets the same refusal inside the writer.
		old := authority.Change{
			Kind:              "commands",
			CommandGeneration: choice.CommandGeneration,
			Generation:        &choice.Generation,
			Input:             []byte(`{"commands":"` + level + `"}`),
		}
		grant, err := (commanding{restarted}).Applied(old)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := grant(asOwner(t.Context())); err != nil || got.Status != connector.RecordRefused || got.Code != string(domain.ErrAuthorityMoved) || saved.file.Text("computer.commands") != "none" {
			t.Fatal(level, got, err)
		}
	}
	state, err := settings.Read(saved.file)
	if err != nil {
		t.Fatal(err)
	}
	grant := approval.Derive(state.Computer, state.Step, time.Time{}).Approval
	if slices.Contains(grant.Capabilities, authority.Shell) || grant.Network != authority.NoNetwork {
		t.Fatal(grant)
	}
	if saved.file.Count("computer.commandGeneration") != 1 || !document.Same(before.At("setup.computer"), saved.file.At("setup.computer")) {
		t.Fatal("lost consent or folder evidence")
	}
}

func TestFullWriteRequiresCurrentRevision(t *testing.T) {
	for _, moved := range []bool{false, true} {
		before := verified(t).With("computer.commands", "none")
		first := before.List("computer.workspaces")[0]
		second := document.New().With("workspaceId", "00000000-0000-4000-8000-000000000099").With("root", "/b").With("label", "B").With("access", "read").With("excludedPaths", []any{})
		before = before.With("computer.workspaces", []any{first, second})
		s, w := open(t, before)
		changes := commanding{s}
		apply, err := changes.Applied(authority.Change{
			Kind:              "commands",
			Input:             []byte(`{"commands":"full"}`),
			CommandGeneration: new(uint64(0)),
			Generation:        new(before.Count("computer.generation")),
			Revision:          new(before.Count("revision")),
		})
		if err != nil {
			t.Fatal(err)
		}
		want, level := connector.RecordDone, authority.FullCommands
		if moved {
			outcome(t, owned(t, s, request.Change{Edit: settings.Visit("verify")}), Done, "")
			want, level = connector.RecordRefused, authority.NoCommands
		}
		got, err := apply(asOwner(t.Context()))
		if err != nil || got.Status != want {
			t.Fatal(moved, got, err)
		}
		state, err := settings.Read(w.file)
		if err != nil {
			t.Fatal(err)
		}
		grant := approval.Derive(state.Computer, state.Step, time.Time{}).Approval
		if state.Computer.Commands != level || grant.Commands != level || slices.Contains(grant.Capabilities, authority.Shell) == moved {
			t.Fatal(moved, state.Computer.Commands, grant)
		}
	}
}

// The guide may grant only over the computer approval the owner saw. A setup
// visit moves the settings revision without changing that approval.
func TestGuideGrantsFollowComputerGeneration(t *testing.T) {
	for _, grant := range []authority.Change{
		{Kind: "access", Input: []byte(`{"workspaceId":"` + folderID + `","access":"write"}`)},
		{Kind: "history", Input: []byte(`{"workspaceId":"` + folderID + `","approved":true}`)},
	} {
		for _, widen := range []bool{false, true} {
			before := verified(t)
			if widen {
				folder := before.List("computer.workspaces")[0].(*document.Object)
				before = before.With("computer.workspaces", []any{folder.With("excludedPaths", []any{"/a/b"})})
			}
			s, w := open(t, before)
			ctx := asOwner(t.Context())
			changes := commanding{s}
			generation := before.Count("computer.generation")
			grant.Generation = &generation
			apply, err := changes.Applied(grant)
			if err != nil {
				t.Fatal(err)
			}
			if widen {
				remove, err := changes.Applied(authority.Change{
					Kind:  "exclude",
					Input: []byte(`{"workspaceId":"` + folderID + `","excludedPaths":[]}`),
				})
				if err != nil {
					t.Fatal(err)
				}
				if got, err := remove(ctx); err != nil || got.Status != connector.RecordDone {
					t.Fatal(got, err)
				}
			} else {
				visit := s.Ask(ctx, request.Asked{
					Kind:  "visitStep",
					Input: []byte(`{"step":"verify"}`),
				})
				if err != nil {
					t.Fatal(err)
				}
				outcome(t, visit, Done, "")
			}
			saved := w.file
			moved := saved.Count("computer.generation") != generation
			if saved.Count("revision") <= before.Count("revision") || moved != widen {
				t.Fatal(grant.Kind, "unexpected intervening change")
			}
			w.order()
			w.mark.asked = nil
			if widen {
				stale := authority.Change{
					Kind:       "exclude",
					Generation: &generation,
					Input:      []byte(`{"workspaceId":"` + folderID + `","excludedPaths":["/a/b"]}`),
				}
				changes.Announced(stale)(ctx)
				if s.announced != nil || len(w.mark.asked) != 0 {
					t.Fatal("announced over a different approval", w.mark.asked)
				}
			}
			changes.Announced(grant)(ctx)
			got, err := apply(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if widen {
				order := w.order()
				if got.Status != connector.RecordRefused || got.Code != codeAuthority || w.file != saved || order != "" || len(w.mark.asked) != 0 || s.announced != nil {
					t.Fatal(grant.Kind, got, order, w.mark.asked)
				}
				continue
			}
			folder := w.file.List("computer.workspaces")[0].(*document.Object)
			if got.Status != connector.RecordDone || w.file.Count("computer.generation") != generation+1 ||
				grant.Kind == "access" && folder.Text("access") != "write" || grant.Kind == "history" && !folder.Flag("gitHistoryApproved") {
				t.Fatal(grant.Kind, got, w.asked)
			}
		}
	}
}

// A change that is announced and then not made is taken back, and one that takes
// something away and may have been made stays held.
func TestAnAnnouncedChangeIsTakenBack(t *testing.T) {
	narrowing := authority.Change{
		Kind:  "exclude",
		Input: []byte(`{"workspaceId":"` + folderID + `","excludedPaths":["/a/b"]}`),
	}
	for name, row := range map[string]struct {
		change  authority.Change
		refused bool
		marked  bool
	}{
		"refused": {narrowing, true, false},
		"unknown": {narrowing, false, true},
		"not a change": {authority.Change{
			Kind:  "rename",
			Input: []byte(`{"name":""}`),
		}, false, false},
	} {
		s, w := open(t, verified(t))
		ctx := byHisCommand(t.Context())
		if !byOwner(ctx) {
			t.Fatal("not the owner's")
		}
		unmade := (commanding{s}).Announced(row.change)(ctx)
		unmade(row.refused)
		if marked := len(w.mark.held.Reductions) > 0 || w.mark.held.Unknown; marked != row.marked {
			t.Errorf("%s: %+v", name, w.mark.held)
		}
	}
}

// memory is the settings file in memory. lose makes a written replacement
// unknown.
type memory struct {
	saved *document.Object
	lose  bool
}

func (m *memory) Load() (*document.Object, error) { return m.saved, nil }

func (m *memory) Save(p repoport.SaveParams) (bool, error) {
	m.saved = p.Document
	return true, nil
}

func (m *memory) SaveConditional(p repoport.SaveConditionalParams) repoport.DocumentWrite {
	for _, ask := range []func() error{p.Fence.BeforeWrite, p.Fence.BeforePublication} {
		if ask != nil && ask() != nil {
			return repoport.DocumentWrite{Written: document.NotWritten}
		}
	}
	m.saved = p.Next
	if m.lose {
		return repoport.DocumentWrite{Written: document.Unknown}
	}
	return repoport.DocumentWrite{
		Written:  document.Committed,
		Document: p.Next,
	}
}

func (m *memory) Fence()      {}
func (m *memory) Room() error { return nil }

// ready is the saved document of a running connector, as the recorded rows
// hold it.
func ready(t *testing.T) *document.Object {
	t.Helper()
	raw, err := os.ReadFile("../../../../../../../tests/fixtures/authority-change-cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var table struct {
		Cases []struct {
			Name string
			Text string
		}
	}
	if err := json.Unmarshal(raw, &table); err != nil {
		t.Fatal(err)
	}
	for _, c := range table.Cases {
		if c.Name != "document:ready" {
			continue
		}
		value, err := document.Decode([]byte(c.Text))
		if err != nil {
			t.Fatal(err)
		}
		object, _ := value.(*document.Object)
		parsed, err := document.Parse(object)
		if err != nil {
			t.Fatal(err)
		}
		return parsed
	}
	t.Fatal("no document")
	return nil
}

func TestTheStoppedDocumentIsOneTurnOfTheSettingsOwner(t *testing.T) {
	for name, row := range map[string]struct {
		current bool
		lose    bool
		status  connector.RecordStatus
	}{
		"written":     {current: true, status: connector.RecordDone},
		"not current": {status: connector.RecordRefused},
		"lost":        {current: true, lose: true, status: connector.RecordUnknown},
	} {
		ctx := context.Background()
		file := &memory{
			saved: ready(t),
			lose:  row.lose,
		}
		owner := New(Deps{
			Documents: file,
			IDs:       freshIDs(func() string { return "00000000-0000-4000-8000-000000000001" }),
		})
		out := owner
		if out.Current(ctx) != nil {
			t.Fatal("nothing is shown before the owner read the file")
		}
		owner.Initialize(ctx, false)
		before := out.Current(ctx)
		var intent journal.StopSettingsPlan
		stopped := out.Stop(ctx, capabilityport.AuthorityRecordsStopParams{
			Selection: settings.Selection{
				EffectID:            "effect",
				ExpectedRevision:    before.Count("revision"),
				ExpectedDigest:      settings.DocumentDigest(before),
				ComputerGeneration:  before.Count("computer.generation"),
				ConnectorGeneration: before.Count("connectors.secureMcp.generation"),
				ConsentDigest:       settings.ConsentDigest(before),
			},
			At:      time.Date(2026, 10, 4, 9, 0, 0, 0, time.UTC),
			Admit:   func(_ context.Context, plan journal.StopSettingsPlan) error { intent = plan; return nil },
			Current: func() bool { return row.current },
		})
		recorded, receipt := stopped.Recorded, stopped.Receipt
		if recorded.Status != row.status {
			t.Fatal(name, recorded.Status, recorded.Code)
		}
		if row.status != connector.RecordDone {
			if receipt.EffectID != "" || recorded.Code != "SETTINGS_WRITE_FAILED" {
				t.Fatal(name, receipt, recorded.Code)
			}
			continue
		}
		// The digest of the stopped document over the same one at the same time.
		const written = "64561fdeb976fde186884c0360860d4fb519cf57e000d1c8cf77a949978398d6"
		if receipt.EffectID != "effect" || receipt.DocumentDigest != intent.NextDigest ||
			receipt.DocumentDigest != written || settings.DocumentDigest(file.saved) != written {
			t.Fatal(name, receipt, intent)
		}
	}
}

func TestWithdrawalAfterPolicySaveAndInterveningReduction(t *testing.T) {
	for _, intervenes := range []bool{false, true} {
		s, w := open(t, verified(t).With("computer.commands", "full").Without("computer.filePolicy"))
		ctx := asOwner(t.Context())
		changes := commanding{s}
		withdraw := authority.Change{
			Kind:       "commands",
			ReduceOnly: true,
			Input:      []byte(`{"commands":"workspace"}`),
		}
		apply, err := changes.Applied(withdraw)
		if err != nil {
			t.Fatal(err)
		}
		w.submit = errPort
		setPolicy, err := changes.Applied(authority.Change{
			Kind:  "policy",
			Input: []byte(`{"filePolicy":"approved-roots-v1"}`),
		})
		if err != nil {
			t.Fatal(err)
		}
		policy, err := setPolicy(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if policy.Status != connector.RecordUnknown || w.file.Text("computer.filePolicy") != "approved-roots-v1" {
			t.Fatal("expected a committed policy change with a lost answer", policy.Status)
		}
		w.submit = nil
		if intervenes {
			lower, err := changes.Applied(authority.Change{
				Kind:       "commands",
				ReduceOnly: true,
				Input:      []byte(`{"commands":"none"}`),
			})
			if err != nil {
				t.Fatal(err)
			}
			if got, err := lower(ctx); err != nil || got.Status != connector.RecordDone {
				t.Fatal(got.Status, got.Code, err)
			}
		}
		changes.Announced(withdraw)(ctx)
		if (s.announced != nil) == intervenes {
			t.Fatal("marked the wrong withdrawal")
		}
		got, err := apply(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if intervenes {
			if got.Status != connector.RecordRefused || got.Code != codeAuthority || w.file.Text("computer.commands") != "none" {
				t.Fatal("widened a later withdrawal", got.Status, got.Code)
			}
		} else if got.Status != connector.RecordDone || w.file.Text("computer.commands") != "workspace" {
			t.Fatal("lost the withdrawal", got.Status, got.Code)
		}
	}
}

type booking struct {
	settled  func(context.Context) func()
	publish  func(context.Context) (func(), string)
	changing func() bool
}

func (b booking) HoldSettled(ctx context.Context) func() {
	if b.settled == nil {
		return nil
	}
	return b.settled(ctx)
}

func (booking) HoldChange(context.Context) func() {
	return nil
}

func (b booking) HoldPublication(ctx context.Context) *capabilityport.HoldPublicationResult {
	if b.publish == nil {
		return &capabilityport.HoldPublicationResult{Release: func() {}}
	}
	release, refusal := b.publish(ctx)
	return &capabilityport.HoldPublicationResult{
		Release: release,
		Refused: refusal,
	}
}

func (b booking) Changing() bool {
	return b.changing != nil && b.changing()
}
