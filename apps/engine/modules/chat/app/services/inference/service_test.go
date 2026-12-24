package inference_test

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/inference"
	domaininference "github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// These tests exercise app sequencing with synthetic ports, not provider effects.
type clock struct {
	now     uint64
	samples []uint64
}

// inferred keeps the outcome value shape; the operation never reports an error.
func inferred(s *inference.Service, ctx context.Context, b domaininference.Binding, input []domaininference.InputItem) domaininference.Outcome {
	out, err := s.Infer(ctx, inference.InferCommand{Binding: b, Input: input})
	if err != nil || out == nil {
		panic("inference without an outcome")
	}
	return out.Outcome
}

func (c *clock) NowMillis() uint64 {
	if len(c.samples) > 0 {
		now := c.samples[0]
		c.samples = c.samples[1:]
		return now
	}
	return c.now
}

type controlledDeadline struct{}

func (controlledDeadline) Limit(ctx context.Context, _ uint64) (context.Context, context.CancelFunc, error) {
	bounded, cancel := context.WithCancel(ctx)
	return bounded, cancel, nil
}

type authority struct {
	current bool
	after   func() error
}

func (a *authority) WithCurrent(ctx context.Context, b domaininference.Binding, f func() error) error {
	if !a.current || ctx.Err() != nil {
		return domaininference.Withdrawn
	}
	err := f()
	if a.after != nil {
		if afterErr := a.after(); afterErr != nil {
			return afterErr
		}
	}
	return err
}

type credentials struct {
	value domaininference.Credential
	after func()
	err   error
	calls int
}

func (c *credentials) Acquire(context.Context, domaininference.Selection) (domaininference.Credential, error) {
	c.calls++
	if c.after != nil {
		c.after()
	}
	return c.value, c.err
}

type transport struct {
	outcome   domaininference.Outcome
	preflight func(domaininference.Dispatch) error
	after     func()
	calls     int
	request   domaininference.Dispatch
}

func (t *transport) Preflight(r domaininference.Dispatch) error {
	if t.preflight != nil {
		return t.preflight(r)
	}
	return domaininference.ValidateRequest(r)
}

func (t *transport) Infer(ctx context.Context, c domaininference.Credential, r domaininference.Dispatch) domaininference.Outcome {
	t.calls++
	t.request = r
	if t.after != nil {
		t.after()
	}
	return t.outcome
}

type ledger struct {
	used                      map[string]bool
	reservations, settlements int
	reserveError, settleError error
	afterReserve, afterSettle func()
	stored                    domaininference.Outcome
	binding                   domaininference.Binding
	digest                    string
}

func (l *ledger) Reserve(ctx context.Context, b domaininference.Binding, digest string) (bool, error) {
	l.reservations++
	l.binding, l.digest = b, digest
	if l.reserveError != nil {
		return false, l.reserveError
	}
	if l.used[b.OperationID] {
		return false, nil
	}
	l.used[b.OperationID] = true
	if l.afterReserve != nil {
		l.afterReserve()
	}
	return true, nil
}

func (l *ledger) Settle(ctx context.Context, b domaininference.Binding, o domaininference.Outcome) error {
	l.settlements++
	l.stored = o
	if l.afterSettle != nil {
		l.afterSettle()
	}
	return l.settleError
}

type publication struct {
	calls int
	text  string
	err   error
}

func (p *publication) Publish(b domaininference.Binding, o domaininference.Outcome) error {
	p.calls++
	p.text = o.Text
	return p.err
}

type fixture struct {
	service     *inference.Service
	binding     domaininference.Binding
	input       []domaininference.InputItem
	c           *clock
	a           *authority
	credentials *credentials
	transport   *transport
	ledger      *ledger
	publication *publication
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{c: &clock{now: 1}, a: &authority{current: true}, ledger: &ledger{used: make(map[string]bool)}, publication: &publication{}}
	f.input = []domaininference.InputItem{{Kind: "message", Role: "developer", Content: "Summarize selected text."}, {Kind: "message", Role: "user", Content: "A controlled document."}}
	hash, err := domaininference.InputHash(intent.SHA256{}, f.input)
	if err != nil {
		t.Fatal(err)
	}
	f.binding = domaininference.Binding{OperationID: "operation", ProfileID: "profile", BackendGeneration: "backend", OwnerID: "owner", SessionID: "session", DeadlineMillis: 100, Context: domaininference.ContextSelection{CheckpointID: "checkpoint", InputHash: hash, EstimatedTokens: 10, TokenLimit: 100}, Selection: domaininference.Selection{Backend: domaininference.PlanBackend, Account: domaininference.AccountIdentity{Issuer: "https://auth.openai.com", Subject: "subject", ClientID: "issued-client", HostID: "urn:uuid:11111111-1111-4111-8111-111111111111", Epoch: 1}, ConsentID: "consent", ConsentRevision: 1, Model: domaininference.ModelSelection{Slug: "controlled-model", Effort: "high", CapabilityEvidence: "controlled-capability", CatalogueEpoch: 1}}}
	f.credentials = &credentials{value: domaininference.Credential{Account: f.binding.Selection.Account, AccessToken: "synthetic-credential", Generation: 1, ExpiresAtMillis: 200, RequestedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, GrantedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}}}
	f.transport = &transport{outcome: domaininference.Outcome{State: domaininference.Completed, ResponseID: "resp_controlled", Text: "Controlled summary."}}
	f.service, err = inference.New(capability.InferenceOptions{Clock: f.c, Deadline: controlledDeadline{}, Digester: intent.SHA256{}, Intents: codec.Inference{}, Credentials: f.credentials, Transport: f.transport, Authority: f.a, Ledger: f.ledger, Publication: f.publication})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSelectedSummaryPublishesOnlyFinalOnceAndJournalContainsNoText(t *testing.T) {
	f := newFixture(t)
	got := inferred(f.service, context.Background(), f.binding, f.input)
	if got.State != domaininference.Completed || got.Text != "Controlled summary." || f.publication.calls != 1 || f.transport.calls != 1 || f.ledger.stored.Text != "" || f.transport.request.Model != f.binding.Selection.Model || f.transport.request.DeadlineMillis != f.binding.DeadlineMillis {
		t.Fatalf("unexpected completion: %+v", got)
	}
	if again := inferred(f.service, context.Background(), f.binding, f.input); again.Code != domaininference.AlreadyReserved || f.transport.calls != 1 || f.publication.calls != 1 {
		t.Fatal("consumed operation redispatched")
	}
}

func TestWithdrawalAroundEachIOPreventsSendOrDisclosure(t *testing.T) {
	for _, stage := range []string{"before", "reserve", "credentials", "transport", "settle"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			withdraw := func() { f.a.current = false }
			switch stage {
			case "before":
				withdraw()
			case "reserve":
				f.ledger.afterReserve = withdraw
			case "credentials":
				f.credentials.after = withdraw
			case "transport":
				f.transport.after = withdraw
			case "settle":
				f.ledger.afterSettle = withdraw
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if got.Text != "" || f.publication.calls != 0 {
				t.Fatal("withdrawn output published")
			}
			if stage == "transport" || stage == "settle" {
				if got.State != domaininference.Suppressed || got.RemoteState != domaininference.Completed || f.transport.calls != 1 {
					t.Fatalf("original completion lost: %+v", got)
				}
			} else if f.transport.calls != 0 {
				t.Fatal("request after withdrawn consent")
			}
		})
	}
}

func TestRefusalBeforeWriteAndConsumerCloseAfterIORemainDistinct(t *testing.T) {
	t.Run("deadline", func(t *testing.T) {
		f := newFixture(t)
		f.c.now = 100
		got := inferred(f.service, context.Background(), f.binding, f.input)
		if got.State != domaininference.NotSent || f.transport.calls != 0 || f.ledger.reservations != 0 {
			t.Fatal("expired dispatch")
		}
	})
	t.Run("consumer closes", func(t *testing.T) {
		f := newFixture(t)
		ctx, cancel := context.WithCancel(context.Background())
		f.transport.after = cancel
		got := inferred(f.service, ctx, f.binding, f.input)
		if got.State != domaininference.Suppressed || got.RemoteState != domaininference.Completed || f.publication.calls != 0 || f.transport.calls != 1 {
			t.Fatal("local disconnect changed remote outcome")
		}
	})
	t.Run("expired during IO", func(t *testing.T) {
		f := newFixture(t)
		f.transport.after = func() { f.c.now = 100 }
		got := inferred(f.service, context.Background(), f.binding, f.input)
		if got.State != domaininference.Suppressed || f.publication.calls != 0 {
			t.Fatal("late text disclosed")
		}
	})
}

func TestCredentialAndContextMismatchRefuseWithoutFallback(t *testing.T) {
	for _, kind := range []string{"account", "scope", "expiry", "context", "budget", "backend"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			switch kind {
			case "account":
				f.credentials.value.Account.Epoch++
			case "scope":
				f.credentials.value.GrantedScopes = []string{"resource.invoke"}
			case "expiry":
				f.credentials.value.ExpiresAtMillis = 1
			case "context":
				f.input[1].Content = "changed"
			case "budget":
				f.binding.Context.EstimatedTokens = 101
			case "backend":
				f.binding.Selection.Backend = "api-key"
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if got.State != domaininference.NotSent || got.Text != "" || f.transport.calls != 0 || f.publication.calls != 0 {
				t.Fatal("invalid selection dispatched")
			}
		})
	}
}

func TestFailedAndUncertainIOCannotPublishPartialOrReplay(t *testing.T) {
	for _, kind := range []string{"reserve", "settle", "provider", "malformed", "private diagnostic"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t)
			switch kind {
			case "reserve":
				f.ledger.reserveError = errors.New("synthetic private detail")
			case "settle":
				f.ledger.settleError = errors.New("synthetic private detail")
			case "provider":
				f.transport.outcome = domaininference.Outcome{State: domaininference.Failed, Code: "INFERENCE_MODEL_DENIED"}
			case "malformed":
				f.transport.outcome = domaininference.Outcome{State: domaininference.Failed, Text: "partial"}
			case "private diagnostic":
				f.transport.outcome = domaininference.Outcome{State: domaininference.Unknown, Code: "synthetic private detail"}
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if got.Text != "" || f.publication.calls != 0 || strings.Contains(string(got.Code), "private") {
				t.Fatal("failed output leaked")
			}
			if f.ledger.stored.Text != "" {
				t.Fatal("journal retained text")
			}
			if kind != "reserve" {
				_ = inferred(f.service, context.Background(), f.binding, f.input)
				if f.transport.calls != 1 {
					t.Fatal("uncertain operation replayed")
				}
			}
		})
	}
}

func TestOrderedFunctionHistoryCannotLoseOrInventResults(t *testing.T) {
	f := newFixture(t)
	valid := []domaininference.InputItem{{Kind: "message", Role: "user", Content: "previous"}, {Kind: "function_call", CallID: "call-a", Name: "read_selected", Arguments: `{"path":"synthetic"}`}, {Kind: "function_call_output", CallID: "call-a", Content: "result"}, {Kind: "message", Role: "user", Content: "summarize"}}
	r := domaininference.Dispatch{Model: f.binding.Selection.Model, Input: valid}
	if domaininference.ValidateRequest(r) != nil {
		t.Fatal("complete history rejected")
	}
	for _, items := range [][]domaininference.InputItem{valid[:2], {valid[2]}, append(append([]domaininference.InputItem(nil), valid...), valid[2]), {{Kind: "message", Role: "system", Content: "unsupported"}}, {{Kind: "message", Role: "user", Content: string([]byte{0xff})}}} {
		r.Input = items
		if domaininference.ValidateRequest(r) == nil {
			t.Fatal("invalid history admitted")
		}
	}
	a, _ := domaininference.InputHash(intent.SHA256{}, valid)
	b, _ := domaininference.InputHash(intent.SHA256{}, []domaininference.InputItem{valid[3], valid[0], valid[1], valid[2]})
	if a == b {
		t.Fatal("history order absent from hash")
	}
}

func TestPublicationUncertaintyNeverClaimsSuppressionOrReplays(t *testing.T) {
	for _, stage := range []string{"publication error", "post-publication authority error"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			if stage == "publication error" {
				f.publication.err = errors.New("synthetic private detail")
			} else {
				f.a.after = func() error {
					if f.publication.calls > 0 {
						return domaininference.Withdrawn
					}
					return nil
				}
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if got.State != domaininference.Unknown || got.RemoteState != domaininference.Completed || got.Code != domaininference.PublicationUnknown || got.Text != "" || f.publication.calls != 1 {
				t.Fatalf("publication uncertainty misclassified: %+v", got)
			}
			_ = inferred(f.service, context.Background(), f.binding, f.input)
			if f.transport.calls != 1 || f.publication.calls != 1 {
				t.Fatal("uncertain publication replayed")
			}
		})
	}
}

func TestCredentialRefreshUncertaintyIsPreservedWithoutPrivateDetail(t *testing.T) {
	f := newFixture(t)
	f.credentials.err = domaininference.CredentialRefreshUnknown
	got := inferred(f.service, context.Background(), f.binding, f.input)
	if got.State != domaininference.NotSent || got.Code != domaininference.CredentialRefreshUnknown || f.transport.calls != 0 {
		t.Fatalf("refresh uncertainty lost: %+v", got)
	}
}

func TestZeroAndRollbackClockAfterCredentialsRefuseDispatch(t *testing.T) {
	for _, now := range []uint64{0, 19} {
		f := newFixture(t)
		f.c.now = 20
		f.credentials.after = func() { f.c.now = now }
		got := inferred(f.service, context.Background(), f.binding, f.input)
		if got.State != domaininference.NotSent || f.transport.calls != 0 || f.publication.calls != 0 {
			t.Fatal("invalid clock authorized IO")
		}
	}
}

func TestCredentialExpirySampleParticipatesInClockFence(t *testing.T) {
	f := newFixture(t)
	f.c.samples = []uint64{10, 10, 10, 20, 19}
	got := inferred(f.service, context.Background(), f.binding, f.input)
	if got.State != domaininference.NotSent || f.credentials.calls != 1 || f.transport.calls != 0 || f.publication.calls != 0 {
		t.Fatal("rollback from credential expiry sample authorized dispatch")
	}
}

// Synthetic ports exercise owned app lifetime policy, not provider cancellation
// or durable owner implementations. Actual production HTTP/grant composition is
// covered independently in the adapter package.
func FuzzOperationWithdrawalAndNoReplay(f *testing.F) {
	for stage := uint8(0); stage < 9; stage++ {
		f.Add(stage, []byte("selected café 🌊"))
	}
	f.Fuzz(func(t *testing.T, stage uint8, payload []byte) {
		if len(payload) > 1024 {
			payload = payload[:1024]
		}
		fixture := newFixture(t)
		fixture.input[1].Content = string(payload)
		hash, err := domaininference.InputHash(intent.SHA256{}, fixture.input)
		if err != nil {
			t.Fatal(err)
		}
		fixture.binding.Context.InputHash = hash
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		switch stage % 9 {
		case 0:
			fixture.credentials.value.Account.Epoch++
		case 1:
			fixture.credentials.after = func() { fixture.a.current = false }
		case 2:
			fixture.transport.after = func() { fixture.a.current = false }
		case 3:
			fixture.transport.outcome = domaininference.Outcome{State: domaininference.Unknown, Code: "INFERENCE_TRANSPORT_UNKNOWN"}
		case 4:
			fixture.transport.outcome = domaininference.Outcome{State: domaininference.Failed, Code: "INFERENCE_MODEL_DENIED"}
		case 5:
			fixture.transport.after = cancel
		case 6:
			fixture.ledger.afterSettle = func() { fixture.c.now = fixture.binding.DeadlineMillis }
		case 7:
			fixture.publication.err = errors.New("synthetic private diagnostic")
		case 8:
			fixture.a.after = func() error {
				if fixture.publication.calls > 0 {
					return domaininference.Withdrawn
				}
				return nil
			}
		}
		got := inferred(fixture.service, ctx, fixture.binding, fixture.input)
		if got.State == domaininference.Completed || got.Text != "" || fixture.ledger.stored.Text != "" {
			t.Fatal("withdrawn/uncertain data became a final answer")
		}
		requests, publications := fixture.transport.calls, fixture.publication.calls
		if !utf8.Valid(payload) && (requests != 0 || publications != 0) {
			t.Fatal("invalid UTF8 crossed inference boundary")
		}
		_ = inferred(fixture.service, ctx, fixture.binding, fixture.input)
		if fixture.transport.calls != requests || fixture.publication.calls != publications || requests > 1 || publications > 1 {
			t.Fatal("original operation replayed")
		}
	})
}

func TestPreflightCannotMutateOriginalRequestOrLifetime(t *testing.T) {
	for _, stage := range []string{"input mutation", "withdrawal", "cancel", "deadline", "clock rollback", "error"} {
		t.Run(stage, func(t *testing.T) {
			f := newFixture(t)
			f.c.now = 20
			original := append([]domaininference.InputItem(nil), f.input...)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			f.transport.preflight = func(r domaininference.Dispatch) error {
				calls++
				r.Input[0].Content = "replacement"
				r.Model.Slug = "replacement"
				r.DeadlineMillis = 1000
				switch stage {
				case "withdrawal":
					f.a.current = false
				case "cancel":
					cancel()
				case "deadline":
					f.c.now = f.binding.DeadlineMillis
				case "clock rollback":
					f.c.now = 19
				case "error":
					return domaininference.Invalid
				}
				return nil
			}
			got := inferred(f.service, ctx, f.binding, f.input)
			if calls != 1 || f.input[0] != original[0] {
				t.Fatal("preflight changed caller input or did not run")
			}
			if stage == "input mutation" {
				if got.State != domaininference.Completed || f.transport.request.Input[0] != original[0] || f.transport.request.Model != f.binding.Selection.Model || f.transport.request.DeadlineMillis != f.binding.DeadlineMillis {
					t.Fatal("preflight retargeted the immutable send")
				}
			} else if got.State != domaininference.NotSent || f.ledger.reservations != 0 || f.credentials.calls != 0 || f.transport.calls != 0 || f.publication.calls != 0 {
				t.Fatalf("invalidated preflight entered owner IO: %+v", got)
			}
		})
	}
}

type preflightDigester struct {
	calls int
	after func()
}

func (d *preflightDigester) Digest(raw []byte) (string, error) {
	d.calls++
	if d.calls == 2 {
		d.after()
	}
	return (intent.SHA256{}).Digest(raw)
}

func TestIntentDigestionCannotExtendPreflightAuthority(t *testing.T) {
	f := newFixture(t)
	d := &preflightDigester{after: func() { f.a.current = false }}
	service, err := inference.New(capability.InferenceOptions{Clock: f.c, Deadline: controlledDeadline{}, Digester: d, Intents: codec.Inference{}, Credentials: f.credentials, Transport: f.transport, Authority: f.a, Ledger: f.ledger, Publication: f.publication})
	if err != nil {
		t.Fatal(err)
	}
	got := inferred(service, context.Background(), f.binding, f.input)
	if d.calls != 2 || got.State != domaininference.NotSent || f.ledger.reservations != 0 || f.credentials.calls != 0 || f.transport.calls != 0 {
		t.Fatal("intent digest withdrawal entered owner IO")
	}
}

func TestPreflightDoesNotReopenConsumedUnknownOperation(t *testing.T) {
	f := newFixture(t)
	f.transport.outcome = domaininference.Outcome{State: domaininference.Unknown, Code: "INFERENCE_TRANSPORT_UNKNOWN"}
	if got := inferred(f.service, context.Background(), f.binding, f.input); got.State != domaininference.Unknown {
		t.Fatal("original unknown not preserved")
	}
	f.transport.preflight = func(domaininference.Dispatch) error { return domaininference.Invalid }
	if got := inferred(f.service, context.Background(), f.binding, f.input); got.Code != domaininference.Invalid {
		t.Fatal("invalid preflight accepted")
	}
	f.transport.preflight = nil
	if got := inferred(f.service, context.Background(), f.binding, f.input); got.Code != domaininference.AlreadyReserved || f.credentials.calls != 1 || f.transport.calls != 1 || f.ledger.settlements != 1 || !f.ledger.used[f.binding.OperationID] {
		t.Fatal("validation reopened the original consumed operation")
	}
}

type capturedDigester struct{ last []byte }

func (d *capturedDigester) Digest(raw []byte) (string, error) {
	d.last = append([]byte(nil), raw...)
	return (intent.SHA256{}).Digest(raw)
}

// The ledger recognizes a repeated operation by the digest of these bytes.
func TestReservedIntentBytesAreStable(t *testing.T) {
	f := newFixture(t)
	d := &capturedDigester{}
	service, err := inference.New(capability.InferenceOptions{Clock: f.c, Deadline: controlledDeadline{}, Digester: d, Intents: codec.Inference{}, Credentials: f.credentials, Transport: f.transport, Authority: f.a, Ledger: f.ledger, Publication: f.publication})
	if err != nil {
		t.Fatal(err)
	}
	if got := inferred(service, context.Background(), f.binding, f.input); got.State != domaininference.Completed {
		t.Fatal(got)
	}
	const want = `{"Binding":{"OperationID":"operation","ProfileID":"profile","BackendGeneration":"backend","OwnerID":"owner","SessionID":"session","Selection":{"Backend":"chatgpt-plan-responses","Account":{"Issuer":"https://auth.openai.com","Subject":"subject","ClientID":"issued-client","HostID":"urn:uuid:11111111-1111-4111-8111-111111111111","Epoch":1},"ConsentID":"consent","ConsentRevision":1,"Model":{"Slug":"controlled-model","Effort":"high","CapabilityEvidence":"controlled-capability","CatalogueEpoch":1}},"Context":{"CheckpointID":"checkpoint","InputHash":"d67a551c295164c5efddb08fb2b964225f19febe1587b8c6fc2fc3b352091523","EstimatedTokens":10,"TokenLimit":100},"DeadlineMillis":100},"Request":{"Model":{"Slug":"controlled-model","Effort":"high","CapabilityEvidence":"controlled-capability","CatalogueEpoch":1},"Input":[{"Kind":"message","Role":"developer","Content":"Summarize selected text.","CallID":"","Name":"","Arguments":""},{"Kind":"message","Role":"user","Content":"A controlled document.","CallID":"","Name":"","Arguments":""}],"DeadlineMillis":100}}`
	if string(d.last) != want {
		t.Fatalf("intent bytes changed: %s", d.last)
	}
	digest, err := (intent.SHA256{}).Digest([]byte(want))
	if err != nil || f.ledger.reservations != 1 || f.ledger.digest != digest || !reflect.DeepEqual(f.ledger.binding, f.binding) {
		t.Fatal("reservation does not hold the digest of the intent", f.ledger.reservations, f.ledger.digest, err)
	}
}
