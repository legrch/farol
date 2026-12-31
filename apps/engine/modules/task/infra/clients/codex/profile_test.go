package codex

// Controlled pipe evidence only: no provider, process or native boundary.
import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/store"
	"github.com/legrch/farol/apps/engine/modules/task/domain/publication"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/control"
	"github.com/legrch/farol/apps/engine/modules/task/inbound/peers/thread"
	"github.com/legrch/farol/apps/engine/modules/task/infra/child"
)

type foreignSelection struct{ clientport.ProfileSelection }

func TestProfileSelectionKeepsTheExactSealedPair(t *testing.T) {
	s := testSelection()
	sealed := ProfileSelection{Selection: s}
	if sealed.Binding() != s.Binding || sealed.Follows() || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	sealed.Followup = authorityFollowup(s)
	if !sealed.Follows() || SelectedProfile(sealed) != sealed {
		t.Fatal(sealed)
	}
	if SelectedProfile(foreignSelection{sealed}) != (ProfileSelection{}) {
		t.Fatal("foreign selection was adopted")
	}
}

func TestProfileClientsHandOutTheOriginalClientOrNone(t *testing.T) {
	original, _ := newFixture(t)
	s := testSelection()
	sealed := ProfileSelection{Selection: s, Followup: authorityFollowup(s), Interrupt: authorityInterrupt(s)}
	uncertain := errors.New("construction uncertain")
	for name, c := range map[string]struct {
		client *Client
		err    error
	}{"client": {original, nil}, "client-with-error": {original, uncertain}, "refused": {nil, uncertain}, "absent": {nil, nil}} {
		clients := &ProfileClients{New: func(got ProfileSelection, grant func(context.Context, task.Binding) error, dispatch func(context.Context, task.Intent) error) (*Client, error) {
			if got != sealed || grant == nil || dispatch == nil {
				t.Fatal(name, "sealed selection or grants replaced")
			}
			return c.client, c.err
		}}
		handle, err := clients.Open(sealed, func(context.Context, task.Binding) error { return nil }, fixtureDispatchCheck)
		if err != c.err || (handle == nil) != (c.client == nil) || ProfileClient(handle) != c.client {
			t.Fatal(name, handle, err)
		}
	}
	// The native constructor refuses an invalid selection before any effect.
	if handle, err := NewNative().Clients.Open(ProfileSelection{}, nil, nil); handle != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal(handle, err)
	}
}

// The native constructor is inert, so what it was given can be read back without
// a host.
func TestNativeClientsCarryOnlyTheGrantedInterrupt(t *testing.T) {
	s := testSelection()
	allow := func(context.Context, task.Binding) error { return nil }
	for name, q := range map[string]InterruptQualification{"granted": authorityInterrupt(s), "absent": {}} {
		sealed := ProfileSelection{Selection: s, Interrupt: q}
		if sealed.Interrupts() != (name == "granted") {
			t.Fatal(name, "stop reported without its grant")
		}
		handle, err := NewNative().Clients.Open(sealed, allow, fixtureDispatchCheck)
		if err != nil || ProfileClient(handle).interrupt != q {
			t.Fatal(name, "native client lost or invented the grant", err)
		}
		if err := handle.Close(context.Background()); err != nil {
			t.Fatal(err)
		}
	}
	crossed := authorityInterrupt(s)
	crossed.Selection.SocketPath = "/other/socket"
	if handle, err := NewNative().Clients.Open(ProfileSelection{Selection: s, Interrupt: crossed}, allow, fixtureDispatchCheck); handle != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal("unbound grant built a client", err)
	}
}

// Production composes a lifetime from a publication, which has no field that
// grants stop. Whoever adds one changes this test on purpose.
func TestPublishedCompositionOffersNoStop(t *testing.T) {
	x := authoritySnapshot().Selection
	published := Published(&publication.Publication{Binding: x.Binding, ExecutablePath: x.ExecutablePath, ExecutableSHA256: x.ExecutableSHA256,
		SocketPath: x.SocketPath, ExpectedCodexHome: x.ExpectedCodexHome, Protocol: x.Protocol, SchemaSHA256: x.SchemaSHA256,
		Sandbox: x.Sandbox, ApprovalPolicy: x.ApprovalPolicy, GrantedAt: x.GrantedAt, ExpiresAt: x.ExpiresAt,
		HostGeneration: 1, ComputerGeneration: 1, GrantHostGeneration: 1, GrantComputerGeneration: 1, Access: "write",
		VerifiedWorkspaceID: x.Binding.WorkspaceID, VerifiedComputerGeneration: 1,
		Followup: &publication.Followup{Kind: FollowupSchemaKind, Protocol: x.Protocol, BaseSchemaSHA256: x.SchemaSHA256, SchemaSHA256: authorityFollowup(x).Witness.SchemaSHA256}})
	snapshot := published.WithRoute(x.Binding.HostID, x.ScratchRoot).WithScratchIdentity(7, 4)
	if err := snapshot.check(); err != nil {
		t.Fatal("publication is not one a lifetime accepts", err)
	}
	selection, _ := ProfileCurrent(SelectionAuthorityOptions{Selected: snapshot})
	if !SelectedProfile(selection).Follows() || SelectedProfile(selection).Interrupts() {
		t.Fatal("published selection offers stop", selection)
	}
	handle, err := NewNative().Clients.Open(selection, func(context.Context, task.Binding) error { return nil }, fixtureDispatchCheck)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close(context.Background())
	client := ProfileClient(handle)
	r, err := client.Cancel(context.Background(), cancelDispatch(client.selection, "published-stop"), func(task.Reference) error { return nil })
	if !errors.Is(err, task.ErrUnsupported) || r.Code != "TASK_CONTROL_NOT_QUALIFIED" || client.interrupt != (InterruptQualification{}) {
		t.Fatal("production composition offers stop", r, err)
	}
}

func TestProfileAuthorityIsBuiltOnlyWhenAsked(t *testing.T) {
	refused := ProfileAuthority(SelectionAuthorityOptions{})
	if a, err := refused(); a != nil || !errors.Is(err, task.ErrInvalid) {
		t.Fatal("refusal returned a handle", a, err)
	}
	snapshot := authoritySnapshot()
	accepted := ProfileAuthority(SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier: authorityVerifier(func(context.Context, Selection) error { return nil }), Now: func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) }})
	a, err := accepted()
	if err != nil || a == nil {
		t.Fatal(a, err)
	}
	if b, err := a.Resolve(context.Background(), authorityRequest(snapshot)); err != nil || b != snapshot.Selection.Binding {
		t.Fatal(b, err)
	}
}

func TestProfileReadSealsOneQualifiedPublication(t *testing.T) {
	ctx := context.Background()
	snapshot := authoritySnapshot()
	snapshot.Interrupt = authorityInterrupt(snapshot.Selection)
	ref := control.Reference{ThreadID: "thread-exact", TurnID: "turn-exact"}
	reads := 0
	current, exact := snapshot, ref
	var currentErr error
	read := ProfileRead{Source: "publication", HostID: "cpu-host", ScratchRoot: "/cpu/scratch", ScratchDevice: 4, ScratchInode: 5,
		Current: func(_ context.Context, host, scratch string) (AuthoritySnapshot, control.Reference, error) {
			if host != "cpu-host" || scratch != "/cpu/scratch" {
				t.Fatal("publication read over another selection", host, scratch)
			}
			reads++
			return current, exact, currentErr
		},
		Verifier: func() SelectionVerifier {
			return authorityVerifier(func(context.Context, Selection) error { return nil })
		},
		Now: func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) },
	}
	for _, unqualified := range []ProfileRead{{ScratchInode: 5}, {ScratchDevice: 4}} {
		unqualified.Current = read.Current
		if _, err := unqualified.Seal(ctx); err != task.ErrIdentity || reads != 0 {
			t.Fatal("unqualified scratch was read", err)
		}
	}
	currentErr = task.ErrUnknown
	if _, err := read.Seal(ctx); err != task.ErrUnknown {
		t.Fatal(err)
	}
	currentErr, reads = nil, 0
	seal, err := read.Seal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	qualified := snapshot.WithScratchIdentity(4, 5)
	selected := readSelection(snapshot.Selection.Binding, ref)
	if reads != 1 || seal.Source != any("publication") || seal.Snapshot != any(qualified.sealed()) || seal.Selected != any(selected) || SelectedProfile(seal.Selection).Selection != qualified.Selection || SelectedProfile(seal.Selection).Interrupt != qualified.Interrupt {
		t.Fatal("publication sealed differently", seal)
	}
	var fenced error
	fences := 0
	grant, err := seal.Authority(func(context.Context) error { fences++; return fenced })
	if err != nil {
		t.Fatal(err)
	}
	reads = 0
	if err := grant(ctx, qualified.Selection.Binding); err != nil || reads == 0 || fences != 2*reads {
		t.Fatal("current read is not fenced on both sides", err, reads, fences)
	}
	exact.TurnID = "moved"
	if err := grant(ctx, qualified.Selection.Binding); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("moved thread kept its grant", err)
	}
	exact, fenced, reads = ref, task.ErrUnavailable, 0
	if err := grant(ctx, qualified.Selection.Binding); !errors.Is(err, task.ErrUnavailable) || reads != 0 {
		t.Fatal("fenced lifetime was read", err, reads)
	}

	// The reader is bound to the sealed selection and the lifetime's grant.
	client, _ := newFixture(t)
	own := readSelection(client.selection.Binding, ref)
	read.Current = func(context.Context, string, string) (AuthoritySnapshot, control.Reference, error) {
		s := snapshot
		s.Selection = client.selection
		return s, ref, nil
	}
	read.ScratchDevice, read.ScratchInode = 4, 5
	sealed, err := read.Seal(ctx)
	if err != nil {
		t.Fatal(err)
	}
	granted := 0
	reader, err := sealed.Reader(client, func(_ context.Context, b task.Binding) error {
		granted++
		if b != client.selection.Binding {
			t.Fatal("grant asked for another binding")
		}
		return task.ErrState
	})
	if err != nil || granted != 0 {
		t.Fatal(err)
	}
	if got := reader.(*SelectedThreadReader); got.selected != own {
		t.Fatal(got.selected)
	} else if err := got.recheck(ctx, own); err != task.ErrState || granted != 1 {
		t.Fatal(err, granted)
	} else if err := got.recheck(ctx, thread.Selection{}); err != task.ErrIdentity || granted != 1 {
		t.Fatal("foreign selection reached the grant", err)
	}
	if reader, err := sealed.Reader(nil, func(context.Context, task.Binding) error { return nil }); reader != nil || err == nil {
		t.Fatal("reader without its client", reader, err)
	}
}

func TestPublishedReadNeedsACurrentOwnerAndACopiedGrant(t *testing.T) {
	s := testSelection()
	granted := &AuthoritySnapshot{Selection: s, HostGeneration: 3}
	ref := control.Reference{ThreadID: "thread", TurnID: "turn"}
	for _, c := range []struct {
		current bool
		granted *AuthoritySnapshot
	}{{false, granted}, {true, nil}} {
		if out, err := publishedRead(c.current, c.granted, ref); err != task.ErrUnavailable || out != (peer.SelectedPublication{}) {
			t.Fatal(out, err)
		}
	}
	out, err := publishedRead(true, granted, ref)
	if err != nil || out.Binding != s.Binding || out.Reference != (task.Reference{ThreadID: "thread", TurnID: "turn"}) || out.Authority != any(*granted) {
		t.Fatal(out, err)
	}
	// The fence of a selected read compares this value: proofs that join the
	// publication leave it as it was.
	granted.Message, granted.Interrupt, granted.Measured = messageQualification(s), authorityInterrupt(s), true
	proven, err := publishedRead(true, granted, ref)
	if err != nil || proven.Authority != out.Authority {
		t.Fatal("proofs changed what the read is sealed to", proven, err)
	}
	granted.HostGeneration++
	if moved, err := publishedRead(true, granted, ref); err != nil || moved.Authority == out.Authority {
		t.Fatal("a later grant compares equal to the published one", moved, err)
	}
}

// A selected read is sealed to everything but the proofs: its claim and its
// authority hold when they join, before and after the seal.
func TestASealedReadHoldsWhenProofsJoin(t *testing.T) {
	ctx := context.Background()
	plain := authoritySnapshot()
	proven := plain
	proven.Message, proven.Interrupt, proven.Measured = messageQualification(plain.Selection), authorityInterrupt(plain.Selection), true
	current := plain
	ref := control.Reference{ThreadID: "thread", TurnID: "turn"}
	read := ProfileRead{Source: "publication", ScratchDevice: 4, ScratchInode: 5,
		Current: func(context.Context, string, string) (AuthoritySnapshot, control.Reference, error) {
			return current.WithScratchIdentity(4, 5), ref, nil
		},
		Verifier: func() SelectionVerifier {
			return authorityVerifier(func(context.Context, Selection) error { return nil })
		},
		Now: func() time.Time { return plain.Selection.GrantedAt.Add(time.Minute) }}
	open := func() (clientport.ProfileSeal, func() error) {
		seal, err := read.Seal(ctx)
		if err != nil {
			t.Fatal(err)
		}
		grant, err := seal.Authority(func(context.Context) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		return seal, func() error { return grant(ctx, plain.WithScratchIdentity(4, 5).Selection.Binding) }
	}
	before, early := open()
	current = proven
	after, late := open()
	if before.Snapshot != after.Snapshot || before.Source != after.Source || before.Selected != after.Selected {
		t.Fatal("the claim would take another reader", before.Snapshot, after.Snapshot)
	}
	for name, ask := range map[string]func() error{"sealed before": early, "sealed after": late} {
		if err := ask(); err != nil {
			t.Fatal(name, err)
		}
	}
	current = plain
	current.ComputerGeneration++
	current.GrantComputerGeneration, current.VerifiedComputerGeneration = current.ComputerGeneration, current.ComputerGeneration
	if err := early(); !errors.Is(err, task.ErrIdentity) {
		t.Fatal("another publication kept the read", err)
	}
}

func TestProfileCurrentNamesTheGrantOfItsAuthority(t *testing.T) {
	snapshot := authoritySnapshot()
	snapshot.Interrupt = authorityInterrupt(snapshot.Selection)
	selection, authority := ProfileCurrent(SelectionAuthorityOptions{Selected: snapshot, ReadCurrent: func(context.Context) (AuthoritySnapshot, error) { return snapshot, nil },
		Verifier: authorityVerifier(func(context.Context, Selection) error { return nil }), Now: func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) }})
	if selection != clientport.ProfileSelection(ProfileSelection{Selection: snapshot.Selection, Followup: snapshot.Followup, Interrupt: snapshot.Interrupt}) {
		t.Fatal(selection)
	}
	if a, err := authority(); err != nil || a == nil {
		t.Fatal(a, err)
	}
}

func TestPublishedTurnAsksTheLifetimeBeforeEveryPublicationRead(t *testing.T) {
	ctx := context.Background()
	snapshot := authoritySnapshot()
	var calls []string
	var withdrawn, unread error
	source := PublishedTurn{HostID: "cpu-host", ScratchRoot: "/cpu/scratch",
		Current: func(_ context.Context, host, scratch string) (AuthoritySnapshot, error) {
			if host != "cpu-host" || scratch != "/cpu/scratch" {
				t.Fatal("publication read over another route", host, scratch)
			}
			calls = append(calls, "read")
			return snapshot, unread
		},
		Verifier: authorityVerifier(func(context.Context, Selection) error { return nil }),
		Now:      func() time.Time { return snapshot.Selection.GrantedAt.Add(time.Minute) }}
	available := func(context.Context) error { calls = append(calls, "available"); return withdrawn }
	selection, authority, err := source.Follow(ctx, available)
	if err != nil || selection.Binding() != snapshot.Selection.Binding || !slices.Equal(calls, []string{"available", "read"}) {
		t.Fatal(selection, err, calls)
	}
	a, err := authority()
	if err != nil {
		t.Fatal(err)
	}
	calls = nil
	if b, err := a.Resolve(ctx, authorityRequest(snapshot)); err != nil || b != snapshot.Selection.Binding || len(calls) < 2 || calls[0] != "available" || calls[1] != "read" {
		t.Fatal(b, err, calls)
	}
	withdrawn, calls = task.ErrUnavailable, nil
	if _, err := a.Resolve(ctx, authorityRequest(snapshot)); err == nil || slices.Contains(calls, "read") {
		t.Fatal("withdrawn lifetime read the publication", err, calls)
	}
	if selection, authority, err = source.Follow(ctx, available); selection != nil || authority != nil || err != task.ErrUnavailable {
		t.Fatal(selection, err)
	}
	withdrawn, unread = nil, task.ErrUnknown
	if selection, authority, err = source.Follow(ctx, available); selection != nil || authority != nil || err != task.ErrUnknown {
		t.Fatal(selection, err)
	}
}

func TestProfileReadOverCarriesTheScratchIdentity(t *testing.T) {
	read := ProfileRead{Source: "publication", HostID: "cpu-host"}
	over := read.Over(store.SelectedScratch{Path: "/cpu/scratch", Device: 4, Inode: 5})
	if over.ScratchRoot != "/cpu/scratch" || over.ScratchDevice != 4 || over.ScratchInode != 5 || over.Source != read.Source || over.HostID != read.HostID {
		t.Fatal(over)
	}
	if read.ScratchRoot != "" || read.ScratchInode != 0 {
		t.Fatal("selection rewrote the composed read")
	}
}

// The owner reads what is carried only inside its gate, and a refusal of the
// gate, of the carried pair or of the read publishes nothing.
func TestPublishedOwnerReadsUnderItsGate(t *testing.T) {
	granted := &AuthoritySnapshot{Selection: testSelection()}
	held, current, reads := false, true, 0
	var gated, refused error
	gate := func(_ context.Context, inspect func(bool) error) error {
		if gated != nil {
			return gated
		}
		held = true
		defer func() { held = false }()
		return inspect(current)
	}
	owner := PublishedOwner(gate, func() (*AuthoritySnapshot, control.Reference, error) {
		if !held {
			t.Fatal("read outside the gate")
		}
		reads++
		return granted, control.Reference{ThreadID: "thread", TurnID: "turn"}, refused
	})
	out, err := owner(context.Background())
	if err != nil || reads != 1 || out.Reference != (task.Reference{ThreadID: "thread", TurnID: "turn"}) || out.Authority != any(*granted) {
		t.Fatal(out, err, reads)
	}
	current = false
	if out, err = owner(context.Background()); err != task.ErrUnavailable || out != (peer.SelectedPublication{}) {
		t.Fatal("a slot without a binding published", out, err)
	}
	current, refused = true, task.ErrState
	if out, err = owner(context.Background()); err != task.ErrState || out != (peer.SelectedPublication{}) {
		t.Fatal("carried refusal", out, err)
	}
	gated = task.ErrUnknown
	if out, err = owner(context.Background()); err != task.ErrUnknown || out != (peer.SelectedPublication{}) || reads != 3 {
		t.Fatal("gate refusal", out, err, reads)
	}
}

type profileTestStoppable struct{ *Client }

func (profileTestStoppable) Supports(context.Context, task.Binding) (task.Capabilities, error) {
	return task.Capabilities{Create: true, Continue: true, Message: true, Cancel: true}, nil
}

func TestChatCodexOffersNoStop(t *testing.T) {
	stoppable := profileTestStoppable{&Client{}}
	got, err := ForChat(stoppable).Supports(context.Background(), task.Binding{})
	if err != nil || got != (task.Capabilities{Create: true, Continue: true, Message: true}) {
		t.Fatal(got, err)
	}
	if !child.Missing(ForChat(nil)) || !child.Missing(ForChat((*Client)(nil))) {
		t.Fatal("an absent provider was wrapped into a present one")
	}
}

// Each sealed authority keeps what its own verifier saw.
func TestNativeMakesAVerifierForEveryAuthority(t *testing.T) {
	native := NewNative()
	first, second := native.Verifier(), native.Verifier()
	if first == nil || second == nil || first == second {
		t.Fatal("verifiers are shared", first, second)
	}
}
