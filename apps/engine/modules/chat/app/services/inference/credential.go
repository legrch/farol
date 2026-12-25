package inference

import (
	"context"
	"slices"

	"github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	domaininference "github.com/legrch/farol/apps/engine/modules/chat/domain/inference"
	domainowner "github.com/legrch/farol/apps/engine/modules/chat/domain/owner"
)

const (
	ResourceInvokeScope     = "resource.invoke"
	DirectTokensScope       = "chatgpt.tokens.use.direct"
	maxCredentialTokenBytes = 16 << 10
	// Retained selection fences never evict. Ordinary acquisitions reserve the
	// final slot for a local revoke; exhaustion refuses new selection admission.
	maxCredentialSelections = 64
)

type CredentialState string

const (
	CredentialReady      CredentialState = "ready"
	CredentialRefreshing CredentialState = "refreshing"
	CredentialUnknown    CredentialState = "unknown"
	CredentialRevoked    CredentialState = "revoked"
)

// CredentialRecord is a complete secret-store value, never operation metadata.
// ValidatedConsent must come from the owning OAuth/consent flow. This manager
// cannot authorize consent or transfer credentials between identities.
// RefreshProduced distinguishes a refresh-written record from an independently
// qualified consent record. It must persist atomically with the rotated tokens.
// False is an explicit trusted-owner origin assertion, never a default assigned
// when decoding legacy/unknown credential state. It may be cleared only after
// trusted owner requalification with a new account epoch and record revision.
type CredentialRecord struct {
	Revision                                             uint64
	Account                                              domaininference.AccountIdentity
	ConsentID                                            string
	ConsentRevision                                      uint64
	ValidatedConsent                                     bool
	RefreshProduced                                      bool
	State                                                CredentialState
	AccessToken, RefreshToken                            string
	RequestedScopes, GrantedScopes                       []string
	ExpiresAtMillis, EarliestRefreshAtMillis, Generation uint64
}

// CredentialStore is the bounded extension point of the existing secret owner;
// no secret-store implementation is supplied by this feature. Read returns a
// detached selected record. CompareAndSwap atomically replaces ALL fields only
// when the selected record still has expectedRevision. A known mismatch returns
// Conflict and performs no write. Success returns an exact detached receipt;
// any other error, nil or mismatched receipt is an uncertain write, never retried.
// Selection/revocation shares this CAS: a trusted account/client/host/consent
// selection change must advance Account.Epoch and Revision before becoming current.
// Revision pins the exact immutable complete record; fields cannot change under
// the same revision. A refreshing/unknown record is fenced after restart. Even a
// refresh-produced ready record needs this manager's original exact final-CAS
// witness: disk readiness does not prove that the writing owner observed success.
// A fresh manager refuses it without replay, including an acknowledged refresh.
// The store owner must requalify origin under a new epoch/revision for restart
// admission; no durable requalification mechanism is implemented here.
// These calls may perform IO, must obey ctx, and occur outside Gate.
type CredentialStore interface {
	Read(context.Context) (*CredentialRecord, error)
	CompareAndSwap(context.Context, uint64, CredentialRecord) (*CredentialRecord, error)
}

// CredentialPolicy checks the exact currently validated OAuth consent/identity.
// Its authority is independent of Computer renewal. A catalogue entry and a
// requested scope are not consent. The actual app also checks its operation
// authority after Acquire and before provider dispatch/disclosure.
type CredentialPolicy interface {
	Current(context.Context, domaininference.Selection) error
}

// RefreshInput is the one rotating credential handed to the provider.
type RefreshInput struct {
	Account         domaininference.AccountIdentity
	ConsentID       string
	ConsentRevision uint64
	RefreshToken    string
	RequestedScopes []string
	Generation      uint64
}

// RefreshResult is the provider-validated COMPLETE rotating credential result.
// Identity is pinned to the original issuer/subject/client/host/epoch. An absent
// refresh token is not permission to keep the old, possibly rotated token.
type RefreshResult struct {
	Account                                  domaininference.AccountIdentity
	AccessToken, RefreshToken                string
	GrantedScopes                            []string
	ExpiresAtMillis, EarliestRefreshAtMillis uint64
}

type RefreshProvider interface {
	// Returns a detached immutable value. Opaque errors may follow rotation;
	// they never attest that retrying the old refresh token is safe.
	Refresh(context.Context, RefreshInput) (*RefreshResult, error)
}

type credentialKey struct {
	Account         domaininference.AccountIdentity
	ConsentID       string
	ConsentRevision uint64
}

// Content-free witness of the exact full final-CAS receipt. The store contract
// pins every record field under Revision, and the selection key pins identity
// and consent. This is live-origin evidence, never reconstructed from a read.
type credentialWitness struct{ Revision, Generation uint64 }

// CredentialManager performs one-shot app-owned refresh. Gate protects only its
// in-memory fences; no storage/provider IO occurs under it. A store reservation
// persists before refresh IO. Any possible rotation with no exact settlement
// stays fenced both in the durable record and this live manager.
type CredentialManager struct {
	gate                     domainowner.Gate
	clock                    client.InferenceClock
	store                    CredentialStore
	provider                 RefreshProvider
	policy                   CredentialPolicy
	busy, uncertain, revoked map[credentialKey]bool
	tracked                  map[credentialKey]bool
	witnesses                map[credentialKey]credentialWitness
	closed                   bool
	lastClockMillis          uint64
}

func NewCredentialManager(gate domainowner.Gate, clock client.InferenceClock, store CredentialStore, provider RefreshProvider, policy CredentialPolicy) (*CredentialManager, error) {
	if gate == nil || clock == nil || store == nil || provider == nil || policy == nil {
		return nil, domaininference.Invalid
	}
	return &CredentialManager{gate: gate, clock: clock, store: store, provider: provider, policy: policy,
		busy: make(map[credentialKey]bool), uncertain: make(map[credentialKey]bool), revoked: make(map[credentialKey]bool), tracked: make(map[credentialKey]bool), witnesses: make(map[credentialKey]credentialWitness)}, nil
}

func keyOf(s domaininference.Selection) credentialKey {
	return credentialKey{s.Account, s.ConsentID, s.ConsentRevision}
}

func validCredentialSelection(s domaininference.Selection) bool {
	return domaininference.ValidSelection(s)
}

func (m *CredentialManager) begin(s domaininference.Selection) error {
	m.gate.Lock()
	defer m.gate.Unlock()
	k := keyOf(s)
	if m.closed || m.revoked[k] {
		return domaininference.Withdrawn
	}
	if m.uncertain[k] {
		return domaininference.CredentialRefreshUnknown
	}
	if m.busy[k] {
		return domaininference.AlreadyReserved
	}
	if !m.tracked[k] {
		if len(m.tracked) >= maxCredentialSelections-1 {
			return domaininference.CredentialUnavailable
		}
		m.tracked[k] = true
	}
	m.busy[k] = true
	return nil
}

func (m *CredentialManager) end(s domaininference.Selection) {
	m.gate.Lock()
	delete(m.busy, keyOf(s))
	m.gate.Unlock()
}

func (m *CredentialManager) current(ctx context.Context, s domaininference.Selection) error {
	if ctx.Err() != nil {
		return domaininference.Cancelled
	}
	m.gate.Lock()
	revoked := m.closed || m.revoked[keyOf(s)]
	m.gate.Unlock()
	if revoked || m.policy.Current(ctx, s) != nil {
		return domaininference.Withdrawn
	}
	return nil
}

// Clock is a pure injected observation. Serialize its samples to refuse zero or
// rollback without confusing concurrent observation order with clock movement.
func (m *CredentialManager) now() (uint64, error) {
	m.gate.Lock()
	defer m.gate.Unlock()
	now := m.clock.NowMillis()
	if now == 0 || now < m.lastClockMillis {
		return 0, domaininference.CredentialUnavailable
	}
	m.lastClockMillis = now
	return now, nil
}

func (m *CredentialManager) poison(s domaininference.Selection) {
	m.gate.Lock()
	m.uncertain[keyOf(s)] = true
	m.gate.Unlock()
}

func (m *CredentialManager) witnessed(s domaininference.Selection, r CredentialRecord) bool {
	m.gate.Lock()
	defer m.gate.Unlock()
	w, ok := m.witnesses[keyOf(s)]
	return ok && w.Revision == r.Revision && w.Generation == r.Generation
}

func (m *CredentialManager) witness(s domaininference.Selection, r CredentialRecord) {
	m.gate.Lock()
	defer m.gate.Unlock()
	// Acquire admitted this key before IO; this map shares its no-eviction bound.
	if m.tracked[keyOf(s)] {
		m.witnesses[keyOf(s)] = credentialWitness{r.Revision, r.Generation}
	}
}

func copyCredentialRecord(r CredentialRecord) CredentialRecord {
	r.RequestedScopes = append([]string(nil), r.RequestedScopes...)
	r.GrantedScopes = append([]string(nil), r.GrantedScopes...)
	return r
}

func boundedScopes(scopes []string) bool {
	if len(scopes) > 64 {
		return false
	}
	for _, s := range scopes {
		if s == "" || len(s) > 128 {
			return false
		}
	}
	return true
}

func inferenceScopes(scopes []string) bool {
	invoke, direct := false, false
	for _, s := range scopes {
		invoke = invoke || s == ResourceInvokeScope
		direct = direct || s == DirectTokensScope
	}
	return invoke && direct
}

func matchesCredential(r CredentialRecord, s domaininference.Selection) bool {
	return r.Account == s.Account && r.ConsentID == s.ConsentID && r.ConsentRevision == s.ConsentRevision && r.ValidatedConsent
}

func validCredentialRecord(r CredentialRecord) bool {
	return r.Revision != 0 && r.Generation != 0 && r.ExpiresAtMillis != 0 && validCredentialToken(r.AccessToken) && (r.RefreshToken == "" || validCredentialToken(r.RefreshToken)) && boundedScopes(r.RequestedScopes) && boundedScopes(r.GrantedScopes)
}

func validCredentialToken(token string) bool {
	if token == "" || len(token) > maxCredentialTokenBytes {
		return false
	}
	for _, ch := range token {
		if ch <= 32 || ch >= 127 {
			return false
		}
	}
	return true
}

func transientCredential(r CredentialRecord) domaininference.Credential {
	return domaininference.Credential{Account: r.Account, AccessToken: r.AccessToken,
		RequestedScopes: append([]string(nil), r.RequestedScopes...), GrantedScopes: append([]string(nil), r.GrantedScopes...),
		ExpiresAtMillis: r.ExpiresAtMillis, Generation: r.Generation}
}

func sameCredentialRecord(a, b CredentialRecord) bool {
	// Complete equality matters: partial receipts must not attest atomic rotation.
	return a.Revision == b.Revision && a.Account == b.Account && a.ConsentID == b.ConsentID && a.ConsentRevision == b.ConsentRevision &&
		a.ValidatedConsent == b.ValidatedConsent && a.RefreshProduced == b.RefreshProduced && a.State == b.State && a.AccessToken == b.AccessToken && a.RefreshToken == b.RefreshToken &&
		a.ExpiresAtMillis == b.ExpiresAtMillis && a.EarliestRefreshAtMillis == b.EarliestRefreshAtMillis && a.Generation == b.Generation &&
		slices.Equal(a.RequestedScopes, b.RequestedScopes) && slices.Equal(a.GrantedScopes, b.GrantedScopes)
}

func (m *CredentialManager) cas(ctx context.Context, old, next CredentialRecord) error {
	receipt, err := m.store.CompareAndSwap(ctx, old.Revision, copyCredentialRecord(next))
	if err == domaininference.Conflict {
		return domaininference.Conflict
	}
	if err != nil || receipt == nil || !sameCredentialRecord(*receipt, next) {
		return domaininference.PersistenceUnknown
	}
	return nil
}

// unknown records a possible lost rotation. It makes at most one CAS attempt;
// nil/error/conflict are retained as original uncertainty, never reconciled by
// reading a newer record and retrying the provider or persistence effect.
func (m *CredentialManager) unknown(ctx context.Context, s domaininference.Selection, reserved CredentialRecord) {
	m.poison(s)
	if reserved.Revision == ^uint64(0) {
		return
	}
	next := copyCredentialRecord(reserved)
	next.Revision++
	next.State = CredentialUnknown
	_ = m.cas(ctx, reserved, next)
}

func (m *CredentialManager) Acquire(ctx context.Context, s domaininference.Selection) (domaininference.Credential, error) {
	if ctx == nil || !validCredentialSelection(s) {
		return domaininference.Credential{}, domaininference.Invalid
	}
	if err := m.begin(s); err != nil {
		return domaininference.Credential{}, err
	}
	defer m.end(s)
	if err := m.current(ctx, s); err != nil {
		return domaininference.Credential{}, err
	}
	loaded, err := m.store.Read(ctx)
	if err != nil || loaded == nil {
		return domaininference.Credential{}, domaininference.CredentialUnavailable
	}
	r := copyCredentialRecord(*loaded)
	if !matchesCredential(r, s) {
		return domaininference.Credential{}, domaininference.Withdrawn
	}
	switch r.State {
	case CredentialRefreshing, CredentialUnknown:
		m.poison(s)
		return domaininference.Credential{}, domaininference.CredentialRefreshUnknown
	case CredentialRevoked:
		return domaininference.Credential{}, domaininference.Withdrawn
	case CredentialReady:
	default:
		return domaininference.Credential{}, domaininference.CredentialUnavailable
	}
	if r.RefreshProduced && !m.witnessed(s, r) {
		m.poison(s)
		return domaininference.Credential{}, domaininference.CredentialRefreshUnknown
	}
	if !validCredentialRecord(r) {
		return domaininference.Credential{}, domaininference.CredentialUnavailable
	}
	if !inferenceScopes(r.RequestedScopes) || !inferenceScopes(r.GrantedScopes) {
		return domaininference.Credential{}, domaininference.ScopeMissing
	}
	now, err := m.now()
	if err != nil {
		return domaininference.Credential{}, err
	}
	if now < r.ExpiresAtMillis {
		if err := m.current(ctx, s); err != nil {
			return domaininference.Credential{}, err
		}
		return transientCredential(r), nil
	}
	if r.RefreshToken == "" || now < r.EarliestRefreshAtMillis {
		return domaininference.Credential{}, domaininference.CredentialUnavailable
	}
	if r.Revision >= ^uint64(0)-1 || r.Generation == ^uint64(0) {
		return domaininference.Credential{}, domaininference.CredentialUnavailable
	}
	if err := m.current(ctx, s); err != nil {
		return domaininference.Credential{}, err
	}
	reserved := copyCredentialRecord(r)
	reserved.Revision++
	reserved.State = CredentialRefreshing
	if err := m.cas(ctx, r, reserved); err != nil {
		if err == domaininference.PersistenceUnknown {
			m.poison(s)
		}
		return domaininference.Credential{}, err
	}
	if err := m.current(ctx, s); err != nil {
		// No refresh IO occurred; retain the selected reservation as fenced. A
		// new explicit consent flow can replace it, but Acquire does not replay it.
		return domaininference.Credential{}, err
	}
	result, err := m.provider.Refresh(ctx, RefreshInput{Account: r.Account, ConsentID: r.ConsentID, ConsentRevision: r.ConsentRevision,
		RefreshToken: r.RefreshToken, RequestedScopes: append([]string(nil), r.RequestedScopes...), Generation: r.Generation})
	if err != nil || result == nil {
		m.unknown(ctx, s, reserved)
		return domaininference.Credential{}, domaininference.CredentialRefreshUnknown
	}
	now, clockErr := m.now()
	if clockErr != nil || result.Account != r.Account || !validCredentialToken(result.AccessToken) || !validCredentialToken(result.RefreshToken) || result.ExpiresAtMillis <= now || !boundedScopes(result.GrantedScopes) || !inferenceScopes(result.GrantedScopes) {
		m.unknown(ctx, s, reserved)
		return domaininference.Credential{}, domaininference.CredentialRefreshUnknown
	}
	if err := m.current(ctx, s); err != nil {
		m.unknown(ctx, s, reserved)
		return domaininference.Credential{}, err
	}
	next := copyCredentialRecord(reserved)
	next.Revision++
	next.State = CredentialReady
	next.RefreshProduced = true
	next.AccessToken, next.RefreshToken = result.AccessToken, result.RefreshToken
	next.ExpiresAtMillis, next.EarliestRefreshAtMillis = result.ExpiresAtMillis, result.EarliestRefreshAtMillis
	next.GrantedScopes = append([]string(nil), result.GrantedScopes...)
	next.Generation++
	if err := m.cas(ctx, reserved, next); err != nil {
		// Even a known local CAS conflict cannot recover the provider's newly
		// rotated token. Fence this original identity without another write.
		// The old token may already be dead, so the loss is an unknown refresh,
		// whatever the store answered.
		m.poison(s)
		return domaininference.Credential{}, domaininference.CredentialRefreshUnknown
	}
	m.witness(s, next)
	if err := m.current(ctx, s); err != nil {
		return domaininference.Credential{}, err
	}
	return transientCredential(next), nil
}

// Revoke withdraws this local selection immediately and atomically clears its
// selected secret record. It is not a remote OAuth revocation API. Advancing the
// identity epoch makes late refresh CAS and the original selection unusable.
// A failed/uncertain store write remains locally withdrawn; it is never retried.
func (m *CredentialManager) Revoke(ctx context.Context, s domaininference.Selection) error {
	if ctx == nil || !validCredentialSelection(s) {
		return domaininference.Invalid
	}
	m.gate.Lock()
	k := keyOf(s)
	if m.closed || m.revoked[k] {
		m.gate.Unlock()
		return domaininference.Withdrawn
	}
	if !m.tracked[k] && len(m.tracked) >= maxCredentialSelections {
		// Exhaustion withdraws all local selections and permits this one revoke
		// attempt. Later calls are refused, with no retained-fence eviction.
		m.closed = true
	} else {
		m.tracked[k] = true
		m.revoked[k] = true
	}
	m.gate.Unlock()
	if ctx.Err() != nil {
		return domaininference.Cancelled
	}
	loaded, err := m.store.Read(ctx)
	if err != nil || loaded == nil {
		return domaininference.PersistenceUnknown
	}
	r := copyCredentialRecord(*loaded)
	if !matchesCredential(r, s) {
		return domaininference.Withdrawn
	}
	if r.Revision == ^uint64(0) || r.Account.Epoch == ^uint64(0) {
		return domaininference.Invalid
	}
	next := copyCredentialRecord(r)
	next.Revision++
	next.Account.Epoch++
	next.State = CredentialRevoked
	next.ValidatedConsent = false
	next.AccessToken, next.RefreshToken = "", ""
	next.GrantedScopes = nil
	next.ExpiresAtMillis, next.EarliestRefreshAtMillis = 0, 0
	return m.cas(ctx, r, next)
}

var _ client.InferenceCredentials = (*CredentialManager)(nil)
