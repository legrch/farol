package openai_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/chat/app/services/approval"
	inferencesvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/inference"
	domainapproval "github.com/legrch/farol/apps/engine/modules/chat/domain/approval"
	"github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/clients/openai"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/codec"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/gate"
	"github.com/legrch/farol/apps/engine/modules/chat/infra/intent"
)

// Actual app + production builder/parser + actual private account Grant. HTTP,
// selected account, credential storage, journal and publication are controlled.
// This is neither a provider/live billing nor a shipping boot qualification.
type compositionClock struct{ now uint64 }

// inferred keeps the outcome value shape; the operation never reports an error.
func inferred(s *inferencesvc.Service, ctx context.Context, b inference.Binding, input []inference.InputItem) inference.Outcome {
	out, err := s.Infer(ctx, inferencesvc.InferCommand{Binding: b, Input: input})
	if err != nil || out == nil {
		panic("inference without an outcome")
	}
	return out.Outcome
}

func (c *compositionClock) NowMillis() uint64 { return c.now }

type selectedAccount struct {
	sync.Mutex
	selection   inference.Selection
	observation domainapproval.AccountObservation
}

func (s *selectedAccount) WithSelected(ctx context.Context, want inference.Selection, f func(domainapproval.AccountObservation) error) error {
	s.Lock()
	defer s.Unlock()
	if ctx.Err() != nil || s.selection != want {
		return inference.Withdrawn
	}
	return f(s.observation)
}

func (s *selectedAccount) change() {
	s.Lock()
	defer s.Unlock()
	s.selection.Account.Epoch++
	s.selection.Model.CatalogueEpoch++
}

type compositionCredentials struct {
	value inference.Credential
	after func()
}

func (c *compositionCredentials) Acquire(context.Context, inference.Selection) (inference.Credential, error) {
	if c.after != nil {
		c.after()
	}
	return c.value, nil
}

type compositionLedger struct {
	sync.Mutex
	used    map[string]bool
	settles int
	after   func()
	last    inference.Outcome
}

func (l *compositionLedger) Reserve(ctx context.Context, b inference.Binding, digest string) (bool, error) {
	l.Lock()
	defer l.Unlock()
	if l.used[b.OperationID] {
		return false, nil
	}
	l.used[b.OperationID] = true
	return true, nil
}

func (l *compositionLedger) Settle(ctx context.Context, b inference.Binding, o inference.Outcome) error {
	l.settles++
	l.last = o
	if l.after != nil {
		l.after()
	}
	return nil
}

type compositionPublication struct {
	count int
	text  string
	after func()
}

func (p *compositionPublication) Publish(b inference.Binding, o inference.Outcome) error {
	p.count++
	p.text = o.Text
	if p.after != nil {
		p.after()
	}
	return nil
}

type controlledHTTP struct {
	calls, closes int
	before        func()
	body          string
	status        int
	seen          map[string]json.RawMessage
	t             *testing.T
}

func (h *controlledHTTP) RoundTrip(r *http.Request) (*http.Response, error) {
	h.calls++
	h.t.Helper()
	if r.URL.String() != "https://api.openai.com/v1/responses" || r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer synthetic-composition-credential" {
		h.t.Fatal("wrong selected public request")
	}
	if err := json.NewDecoder(r.Body).Decode(&h.seen); err != nil {
		h.t.Fatal(err)
	}
	if h.before != nil {
		h.before()
	}
	return &http.Response{StatusCode: h.status, Header: http.Header{"Content-Type": []string{"text/event-stream"}}, Body: &byteBody{value: []byte(h.body), closed: func() { h.closes++ }}}, nil
}

type byteBody struct {
	value  []byte
	closed func()
}

func (b *byteBody) Read(p []byte) (int, error) {
	if len(b.value) == 0 {
		return 0, io.EOF
	}
	p[0] = b.value[0]
	b.value = b.value[1:]
	return 1, nil
}

func (b *byteBody) Close() error { b.closed(); return nil }

type composed struct {
	service     *inferencesvc.Service
	binding     inference.Binding
	input       []inference.InputItem
	owner       *approval.Service
	selected    *selectedAccount
	credentials *compositionCredentials
	ledger      *compositionLedger
	publication *compositionPublication
	http        *controlledHTTP
	clock       *compositionClock
	authority   *openai.ConsentFence
}

const summaryStream = ": leading keepalive\r\n\r\n" +
	"data: {\"type\":\"response.created\",\"response\":{\"id\":\"resp_composition\",\"status\":\"in_progress\"}}\n\n" +
	"data: {\"type\":\"response.output_text.delta\",\"response_id\":\"resp_composition\",\"delta\":\"Synthetic summary: café 🌊.\"}\n\n" +
	"data: {\"type\":\"response.completed\",\"response\":{\"id\":\"resp_composition\",\"status\":\"completed\"}}\n\n"

func newComposed(t *testing.T) *composed {
	t.Helper()
	f := &composed{ledger: &compositionLedger{used: make(map[string]bool)}, publication: &compositionPublication{}}
	now := uint64(time.Now().UnixMilli())
	c := &compositionClock{now: now}
	f.clock = c
	scope := client.AccountScope{ProfileID: "controlled-profile", BackendGeneration: "controlled-backend", OwnerID: "controlled-owner", SessionID: "controlled-session"}
	observation := domainapproval.AccountObservation{State: "observed", Source: "provider-session-v1", PrincipalKey: strings.Repeat("a", 64), ObservedAtMillis: now, ExpiresAtMillis: now + 60000}
	var err error
	f.owner, err = approval.New(scope, gate.New(), c)
	if err != nil {
		t.Fatal(err)
	}
	minted, err := f.owner.Approve(context.Background(), approval.ApproveCommand{ApprovalID: "controlled-consent", ExpectedRevision: 0, Observation: observation})
	if err != nil {
		t.Fatal(err)
	}
	grant := minted.Grant
	selection := inference.Selection{Backend: inference.PlanBackend, Account: inference.AccountIdentity{Issuer: "https://auth.openai.com", Subject: "controlled-subject", ClientID: "controlled-issued-client", HostID: "urn:uuid:11111111-1111-4111-8111-111111111111", Epoch: 1}, ConsentID: "controlled-consent", ConsentRevision: 1, Model: inference.ModelSelection{Slug: "controlled-model", Effort: "high", CapabilityEvidence: "controlled-account-catalogue", CatalogueEpoch: 1}}
	f.selected = &selectedAccount{selection: selection, observation: observation}
	authority, err := openai.NewConsentFence(grant, scope, selection, f.selected)
	if err != nil {
		t.Fatal(err)
	}
	f.authority = authority
	f.input = []inference.InputItem{{Kind: "message", Role: "developer", Content: "Summarize the explicitly selected text in one sentence."}, {Kind: "message", Role: "user", Content: "Synthetic selected text: The café uses reusable cups near the sea."}}
	hash, err := inference.InputHash(intent.SHA256{}, f.input)
	if err != nil {
		t.Fatal(err)
	}
	f.binding = inference.Binding{OperationID: "controlled-operation", ProfileID: scope.ProfileID, BackendGeneration: scope.BackendGeneration, OwnerID: scope.OwnerID, SessionID: scope.SessionID, Selection: selection, Context: inference.ContextSelection{CheckpointID: "controlled-context", InputHash: hash, EstimatedTokens: 40, TokenLimit: 1000}, DeadlineMillis: now + 30000}
	f.credentials = &compositionCredentials{value: inference.Credential{Account: selection.Account, AccessToken: "synthetic-composition-credential", RequestedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, GrantedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, ExpiresAtMillis: now + 60000, Generation: 1}}
	f.http = &controlledHTTP{body: summaryStream, status: 200, t: t}
	f.service, err = inferencesvc.New(capability.InferenceOptions{Clock: c, Deadline: openai.OperationDeadline{}, Digester: intent.SHA256{}, Intents: codec.Inference{}, Credentials: f.credentials, Authority: authority, Ledger: f.ledger, Publication: f.publication, Transport: openai.New(&http.Client{Transport: f.http})})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// An absent grant or selection source is refused at construction, including a
// typed nil grant.
func TestConsentFenceRefusesAnAbsentWitness(t *testing.T) {
	f := newComposed(t)
	scope := client.AccountScope{ProfileID: f.binding.ProfileID, BackendGeneration: f.binding.BackendGeneration, OwnerID: f.binding.OwnerID, SessionID: f.binding.SessionID}
	minted, err := f.owner.Approve(context.Background(), approval.ApproveCommand{ApprovalID: "second-consent", ExpectedRevision: 1, Observation: f.selected.observation})
	if err != nil {
		t.Fatal(err)
	}
	var absent *approval.Grant
	for name, build := range map[string]func() (*openai.ConsentFence, error){
		"no grant": func() (*openai.ConsentFence, error) {
			return openai.NewConsentFence(nil, scope, f.binding.Selection, f.selected)
		},
		"typed nil grant": func() (*openai.ConsentFence, error) {
			return openai.NewConsentFence(absent, scope, f.binding.Selection, f.selected)
		},
		"no source": func() (*openai.ConsentFence, error) {
			return openai.NewConsentFence(minted.Grant, scope, f.binding.Selection, nil)
		},
	} {
		if fence, err := build(); fence != nil || err != inference.Invalid {
			t.Errorf("%s: %v %v", name, fence, err)
		}
	}
}

func TestProductionCompositionControlledSelectedTextSummary(t *testing.T) {
	f := newComposed(t)
	got := inferred(f.service, context.Background(), f.binding, f.input)
	if got.State != inference.Completed || got.Text != "Synthetic summary: café 🌊." || f.http.calls != 1 || f.http.closes != 1 || f.publication.count != 1 || f.ledger.settles != 1 || f.ledger.last.Text != "" {
		t.Fatalf("composition did not complete: %+v", got)
	}
	if string(f.http.seen["store"]) != "false" || string(f.http.seen["stream"]) != "true" || string(f.http.seen["model"]) != `"controlled-model"` {
		t.Fatal("preview request shape changed")
	}
	for _, unsupported := range []string{"tools", "previous_response_id", "conversation", "background", "max_output_tokens", "temperature", "multi_agent", "metadata", "deadlineMillis"} {
		if _, exists := f.http.seen[unsupported]; exists {
			t.Fatal("unsupported field sent: " + unsupported)
		}
	}
	var items []map[string]any
	if json.Unmarshal(f.http.seen["input"], &items) != nil || len(items) != 2 || items[0]["role"] != "developer" || items[1]["content"] != f.input[1].Content {
		t.Fatal("explicit ordered history lost")
	}
	_ = inferred(f.service, context.Background(), f.binding, f.input)
	if f.http.calls != 1 || f.publication.count != 1 {
		t.Fatal("original operation retried")
	}
}

func TestProductionCompositionStreamFailuresNeverPublishOrRetry(t *testing.T) {
	for _, kind := range []string{"missing terminal", "wrong id", "error after partial", "invalid JSON", "failed status", "empty valid text"} {
		t.Run(kind, func(t *testing.T) {
			f := newComposed(t)
			switch kind {
			case "missing terminal":
				f.http.body = summaryStream[:strings.Index(summaryStream, "data: {\"type\":\"response.completed")]
			case "wrong id":
				f.http.body = strings.Replace(summaryStream, `"response_id":"resp_composition"`, `"response_id":"resp_foreign"`, 1)
			case "error after partial":
				f.http.body = strings.Replace(summaryStream, `"type":"response.completed","response":{"id":"resp_composition","status":"completed"}`, `"type":"error","code":"synthetic-private-message"`, 1)
			case "invalid JSON":
				f.http.body = "data: {invalid}\n\n"
			case "failed status":
				f.http.body = strings.Replace(summaryStream, `"type":"response.completed","response":{"id":"resp_composition","status":"completed"}`, `"type":"response.failed","response":{"id":"resp_composition","status":"failed"}`, 1)
			case "empty valid text":
				f.http.body = strings.Replace(summaryStream, `Synthetic summary: café 🌊.`, "", 1)
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if kind == "empty valid text" {
				if got.State != inference.Completed || got.Text != "" || f.publication.count != 1 {
					t.Fatal("valid empty completed text rejected")
				}
			} else if got.State == inference.Completed || got.Text != "" || f.publication.count != 0 {
				t.Fatalf("failure became answer: %+v", got)
			}
			_ = inferred(f.service, context.Background(), f.binding, f.input)
			if f.http.calls != 1 || f.http.closes != 1 {
				t.Fatal("uncertain stream replayed or retained body")
			}
		})
	}
}

func TestProductionCompositionSelectionAndPrivateGrantWithdrawal(t *testing.T) {
	for _, stage := range []string{"account before", "account after credentials", "account during HTTP", "revoke during HTTP", "account during journal", "consumer close"} {
		t.Run(stage, func(t *testing.T) {
			f := newComposed(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			switch stage {
			case "account before":
				f.selected.change()
			case "account after credentials":
				f.credentials.after = f.selected.change
			case "account during HTTP":
				f.http.before = f.selected.change
			case "revoke during HTTP":
				f.http.before = func() {
					if _, err := f.owner.Revoke(context.Background(), approval.RevokeCommand{ExpectedRevision: 1}); err != nil {
						t.Fatal(err)
					}
				}
			case "account during journal":
				f.ledger.after = f.selected.change
			case "consumer close":
				f.http.before = cancel
			}
			got := inferred(f.service, ctx, f.binding, f.input)
			if got.Text != "" || f.publication.count != 0 {
				t.Fatal("output under changed account/consent/delivery")
			}
			if strings.Contains(stage, "before") || strings.Contains(stage, "credentials") {
				if got.State != inference.NotSent || f.http.calls != 0 {
					t.Fatal("known pre-send refusal lost")
				}
			} else if f.http.calls != 1 {
				t.Fatal("missing original request")
			}
		})
	}
}

// Controlled secret-owner ports preserve full CAS semantics. They use only
// synthetic credentials and inspect the actual operation context deadline.
type compositionStore struct {
	// lose names the write whose receipt never arrives.
	lose int
	sync.Mutex
	record inferencesvc.CredentialRecord
	writes int
	wait   bool
	t      *testing.T
}

func (s *compositionStore) Read(ctx context.Context) (*inferencesvc.CredentialRecord, error) {
	if _, ok := ctx.Deadline(); !ok {
		s.t.Fatal("secret IO context is unbounded")
	}
	if s.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	s.Lock()
	defer s.Unlock()
	r := s.record
	r.RequestedScopes = append([]string(nil), r.RequestedScopes...)
	r.GrantedScopes = append([]string(nil), r.GrantedScopes...)
	return &r, nil
}

func (s *compositionStore) CompareAndSwap(ctx context.Context, revision uint64, next inferencesvc.CredentialRecord) (*inferencesvc.CredentialRecord, error) {
	s.Lock()
	defer s.Unlock()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if revision != s.record.Revision {
		return nil, inference.Conflict
	}
	s.writes++
	s.record = next
	if s.writes == s.lose {
		return nil, errors.New("synthetic private store detail")
	}
	r := next
	r.RequestedScopes = append([]string(nil), next.RequestedScopes...)
	r.GrantedScopes = append([]string(nil), next.GrantedScopes...)
	return &r, nil
}

type compositionRefresh struct {
	t       *testing.T
	account inference.AccountIdentity
	now     uint64
	calls   int
	after   func()
	err     error
}

func (p *compositionRefresh) Refresh(ctx context.Context, r inferencesvc.RefreshInput) (*inferencesvc.RefreshResult, error) {
	p.calls++
	if _, ok := ctx.Deadline(); !ok {
		p.t.Fatal("refresh IO context is unbounded")
	}
	if r.Account != p.account || r.RefreshToken != "synthetic-refresh-old" || r.Generation != 1 {
		p.t.Fatal("refresh crossed original credential")
	}
	if p.after != nil {
		p.after()
	}
	if p.err != nil {
		return nil, p.err
	}
	return &inferencesvc.RefreshResult{Account: p.account, AccessToken: "synthetic-composition-credential", RefreshToken: "synthetic-refresh-new", GrantedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, ExpiresAtMillis: p.now + 60000, EarliestRefreshAtMillis: p.now + 45000}, nil
}

type compositionCredentialPolicy struct {
	binding   inference.Binding
	authority client.InferenceAuthority
}

func (p compositionCredentialPolicy) Current(ctx context.Context, s inference.Selection) error {
	if s != p.binding.Selection {
		return inference.Withdrawn
	}
	return p.authority.WithCurrent(ctx, p.binding, func() error { return nil })
}

func composedCredentialManager(t *testing.T, f *composed) (*inferencesvc.CredentialManager, *compositionStore, *compositionRefresh) {
	t.Helper()
	s := f.binding.Selection
	store := &compositionStore{t: t, record: inferencesvc.CredentialRecord{Revision: 1, Account: s.Account, ConsentID: s.ConsentID, ConsentRevision: s.ConsentRevision, ValidatedConsent: true, State: inferencesvc.CredentialReady, AccessToken: "synthetic-access-expired", RefreshToken: "synthetic-refresh-old", RequestedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, GrantedScopes: []string{"resource.invoke", "chatgpt.tokens.use.direct"}, ExpiresAtMillis: f.clock.now - 1, Generation: 1}}
	provider := &compositionRefresh{t: t, account: s.Account, now: f.clock.now}
	manager, err := inferencesvc.NewCredentialManager(gate.New(), f.clock, store, provider, compositionCredentialPolicy{binding: f.binding, authority: f.authority})
	if err != nil {
		t.Fatal(err)
	}
	f.service, err = inferencesvc.New(capability.InferenceOptions{Clock: f.clock, Deadline: openai.OperationDeadline{}, Digester: intent.SHA256{}, Intents: codec.Inference{}, Credentials: manager, Authority: f.authority, Ledger: f.ledger, Publication: f.publication, Transport: openai.New(&http.Client{Transport: f.http})})
	if err != nil {
		t.Fatal(err)
	}
	return manager, store, provider
}

func TestProductionCompositionRealCredentialRotationAndLostReply(t *testing.T) {
	for _, stage := range []string{"known rotation", "lost rotation reply", "account changes during refresh", "lost final write"} {
		t.Run(stage, func(t *testing.T) {
			f := newComposed(t)
			_, store, provider := composedCredentialManager(t, f)
			switch stage {
			case "lost rotation reply":
				provider.err = errors.New("synthetic private provider detail")
			case "account changes during refresh":
				provider.after = f.selected.change
			case "lost final write":
				store.lose = 2
			}
			got := inferred(f.service, context.Background(), f.binding, f.input)
			if provider.calls != 1 {
				t.Fatal("rotation not one-shot")
			}
			if stage == "known rotation" {
				if got.State != inference.Completed || f.http.calls != 1 || f.publication.count != 1 || store.writes != 2 || store.record.Generation != 2 || store.record.RefreshToken != "synthetic-refresh-new" || !store.record.RefreshProduced {
					t.Fatalf("real manager composition: %+v", got)
				}
			} else if got.State != inference.NotSent || got.Text != "" || f.http.calls != 0 || f.publication.count != 0 {
				t.Fatalf("uncertain/withdrawn refresh authorized inference: %+v", got)
			}
			if (stage == "lost rotation reply" || stage == "lost final write") && got.Code != inference.CredentialRefreshUnknown {
				t.Fatal("refresh uncertainty collapsed")
			}
			_ = inferred(f.service, context.Background(), f.binding, f.input)
			if provider.calls != 1 || f.http.calls > 1 || f.publication.count > 1 {
				t.Fatal("consumed operation replayed")
			}
		})
	}
}

func TestProductionCompositionDeadlineBoundsSecretOwnerIO(t *testing.T) {
	f := newComposed(t)
	f.binding.DeadlineMillis = uint64(time.Now().Add(30 * time.Millisecond).UnixMilli())
	_, store, provider := composedCredentialManager(t, f)
	store.wait = true
	got := inferred(f.service, context.Background(), f.binding, f.input)
	if got.State != inference.NotSent || provider.calls != 0 || f.http.calls != 0 || f.publication.count != 0 {
		t.Fatal("expired secret read authorized IO")
	}
}

func TestProductionCompositionPublicationClosesOrExpiresOperation(t *testing.T) {
	for _, stage := range []string{"caller closes", "deadline expires"} {
		t.Run(stage, func(t *testing.T) {
			f := newComposed(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if stage == "caller closes" {
				f.publication.after = cancel
			} else {
				f.publication.after = func() { f.clock.now = f.binding.DeadlineMillis }
			}
			got := inferred(f.service, ctx, f.binding, f.input)
			if got.State != inference.Unknown || got.RemoteState != inference.Completed || got.Code != inference.PublicationUnknown || got.Text != "" || f.publication.count != 1 || f.http.calls != 1 {
				t.Fatalf("publication lifetime uncertainty lost: %+v", got)
			}
			_ = inferred(f.service, ctx, f.binding, f.input)
			if f.publication.count != 1 || f.http.calls != 1 {
				t.Fatal("late publication replayed")
			}
		})
	}
}

type preflightLedger struct {
	*compositionLedger
	reserves int
}

func (l *preflightLedger) Reserve(ctx context.Context, b inference.Binding, hash string) (bool, error) {
	l.reserves++
	return l.compositionLedger.Reserve(ctx, b, hash)
}

type preflightCredentials struct {
	client.InferenceCredentials
	calls int
}

func (c *preflightCredentials) Acquire(ctx context.Context, s inference.Selection) (inference.Credential, error) {
	c.calls++
	return c.InferenceCredentials.Acquire(ctx, s)
}

func preflightCallInput(id, name, arguments string) []inference.InputItem {
	return []inference.InputItem{
		{Kind: "function_call", CallID: id, Name: name, Arguments: arguments},
		{Kind: "function_call_output", CallID: id, Content: "original result"},
	}
}

// These inputs pass the app's structural validation. The actual wire builder's
// stricter grammar must refuse them before journal or credential/refresh work.
func TestProductionPreflightRejectsWireBeforeOwnerIO(t *testing.T) {
	limitInput := []inference.InputItem{{Kind: "message", Role: "user"}}
	empty, err := json.Marshal(limitInput)
	if err != nil {
		t.Fatal(err)
	}
	limitInput[0].Content = strings.Repeat("x", inference.MaxInputBytes-len(empty))
	cases := map[string][]inference.InputItem{
		"wire cap":      limitInput,
		"call ID":       preflightCallInput("call:1", "observe", `{}`),
		"function name": preflightCallInput("call-1", "observe/selected", `{}`),
		"duplicate key": preflightCallInput("call-1", "observe", `{"a":1,"a":2}`),
		"surrogate":     preflightCallInput("call-1", "observe", `{"x":"\ud800"}`),
		"depth":         preflightCallInput("call-1", "observe", strings.Repeat("[", 33)+"0"+strings.Repeat("]", 33)),
	}
	for name, input := range cases {
		for _, refresh := range []bool{false, true} {
			mode := "ready"
			if refresh {
				mode = "expired"
			}
			t.Run(name+"/"+mode, func(t *testing.T) {
				f := newComposed(t)
				f.input = input
				var err error
				f.binding.Context.InputHash, err = inference.InputHash(intent.SHA256{}, input)
				if err != nil || inference.ValidateRequest(inference.Dispatch{Model: f.binding.Selection.Model, Input: input, DeadlineMillis: f.binding.DeadlineMillis}) != nil {
					t.Fatal("counterexample does not pass app structural validation")
				}
				var credentials client.InferenceCredentials = f.credentials
				var store *compositionStore
				var provider *compositionRefresh
				if refresh {
					credentials, store, provider = composedCredentialManager(t, f)
				}
				c := &preflightCredentials{InferenceCredentials: credentials}
				l := &preflightLedger{compositionLedger: f.ledger}
				service, err := inferencesvc.New(capability.InferenceOptions{Clock: f.clock, Deadline: openai.OperationDeadline{}, Digester: intent.SHA256{}, Intents: codec.Inference{}, Credentials: c, Authority: f.authority, Ledger: l, Publication: f.publication, Transport: openai.New(&http.Client{Transport: f.http})})
				if err != nil {
					t.Fatal(err)
				}
				got := inferred(service, context.Background(), f.binding, input)
				writes, refreshes := 0, 0
				if refresh {
					writes, refreshes = store.writes, provider.calls
				}
				if got.State != inference.NotSent || got.Code != inference.Invalid || l.reserves != 0 || c.calls != 0 || writes != 0 || refreshes != 0 || f.http.calls != 0 || f.publication.count != 0 {
					t.Fatalf("strict wire refusal entered owner IO: outcome=%+v reserve=%d acquire=%d writes=%d refresh=%d HTTP=%d", got, l.reserves, c.calls, writes, refreshes, f.http.calls)
				}
			})
		}
	}
}

// scriptedGrant answers the consent port the way its script says.
type scriptedGrant struct {
	revision uint64
	calls    int
	result   error
	swallow  bool
}

func (g *scriptedGrant) Present() bool { return true }

func (g *scriptedGrant) WithCurrent(_ context.Context, _ client.AccountScope, _ string, _ domainapproval.AccountObservation, f func(client.AccountApproval) error) error {
	err := g.result
	for range g.calls {
		if inner := f(client.AccountApproval{Revision: g.revision}); inner != nil && !g.swallow {
			err = inner
		}
	}
	return err
}

// A port that reports success proves nothing: only one completed inspection
// of the current consent does.
func TestConsentFenceNeedsExactlyOneInspection(t *testing.T) {
	refusal := errors.New("inspection refused")
	for name, c := range map[string]struct {
		grant       scriptedGrant
		revision    uint64
		inspect     error
		want        error
		inspections int
	}{
		"one inspection":      {scriptedGrant{calls: 1}, 0, nil, nil, 1},
		"no inspection":       {scriptedGrant{}, 0, nil, inference.Withdrawn, 0},
		"repeated":            {scriptedGrant{calls: 2, swallow: true}, 0, nil, inference.Withdrawn, 1},
		"swallowed refusal":   {scriptedGrant{calls: 1, swallow: true}, 0, refusal, inference.Withdrawn, 1},
		"swallowed old grant": {scriptedGrant{calls: 1, swallow: true}, 1, nil, inference.Withdrawn, 0},
	} {
		t.Run(name, func(t *testing.T) {
			f := newComposed(t)
			c.grant.revision = f.binding.Selection.ConsentRevision + c.revision
			scope := client.AccountScope{ProfileID: f.binding.ProfileID, BackendGeneration: f.binding.BackendGeneration, OwnerID: f.binding.OwnerID, SessionID: f.binding.SessionID}
			fence, err := openai.NewConsentFence(&c.grant, scope, f.binding.Selection, f.selected)
			if err != nil {
				t.Fatal(err)
			}
			inspections := 0
			err = fence.WithCurrent(context.Background(), f.binding, func() error { inspections++; return c.inspect })
			if err != c.want || inspections != c.inspections {
				t.Fatalf("error %v after %d inspections, want %v after %d", err, inspections, c.want, c.inspections)
			}
		})
	}
}
