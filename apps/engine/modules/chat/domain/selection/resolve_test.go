package selection

import (
	"errors"
	"math/rand"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/chat/domain"
)

func fixture() Snapshot {
	return Snapshot{
		Scope: Scope{
			Route:     Route{"openai", PlanInference, Plan},
			AccountID: "account-a",
		},
		Epoch:            1,
		Revision:         "r1",
		ObservedAtMillis: 100,
		ExpiresAtMillis:  200,
		Source:           SIWC,
		Complete:         true,
		Entries: []Entry{
			{
				Slug:          "text",
				DisplayName:   "Text",
				Efforts:       []string{"balanced", "careful"},
				DefaultEffort: "balanced",
				Capabilities: Capabilities{
					Text:       Yes,
					Image:      No,
					Tools:      No,
					Revision:   "product-v1",
					Provenance: "product-test-matrix",
				},
			},
			{
				Slug:          "vision",
				DisplayName:   "Vision",
				Efforts:       []string{"adaptive"},
				DefaultEffort: "adaptive",
				Capabilities: Capabilities{
					Text:       Yes,
					Image:      Yes,
					Tools:      Unknown,
					Revision:   "product-v1",
					Provenance: "product-test-matrix",
				},
			},
		},
	}
}

func requireCode(t *testing.T, err error, code domain.SelectionCode) {
	t.Helper()
	var policy *domain.SelectionError
	if !errors.As(err, &policy) || policy.Code != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestDeterministicPreferenceAndExplicitRefusal(t *testing.T) {
	s := fixture()
	r, err := Resolve(s, s.Scope, 150, Request{
		Preferences: []Preference{{"text", "careful"}, {"vision", "adaptive"}},
		Requirements: Requirements{
			Text:  true,
			Image: true,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.Pin().Model != "vision" || r.Pin().Effort != "adaptive" {
		t.Fatalf("wrong preference binding: %+v", r.Pin())
	}
	_, err = Resolve(s, s.Scope, 150, Request{
		Slug:         "text",
		Effort:       "careful",
		Preferences:  []Preference{{"vision", "adaptive"}},
		Requirements: Requirements{Image: true},
	})
	requireCode(t, err, domain.SelectionUnsupported)
	_, err = Resolve(s, s.Scope, 150, Request{
		Slug:        "missing",
		Preferences: []Preference{{"vision", "adaptive"}},
	})
	requireCode(t, err, domain.SelectionUnavailable)
}

func TestPolicyNegativeBoundaries(t *testing.T) {
	tests := []struct {
		name   string
		mutate func(*Snapshot, *Scope, *uint64, *Request)
		code   domain.SelectionCode
	}{
		{"account switch", func(s *Snapshot, c *Scope, n *uint64, r *Request) { c.AccountID = "account-b" }, domain.SelectionWrongScope},
		{"expired", func(s *Snapshot, c *Scope, n *uint64, r *Request) { *n = 200 }, domain.SelectionStale},
		{"future", func(s *Snapshot, c *Scope, n *uint64, r *Request) { *n = 99 }, domain.SelectionStale},
		{"partial list", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Complete = false }, domain.SelectionPartial},
		{"disappearing model", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries = s.Entries[1:] }, domain.SelectionUnavailable},
		{"duplicate slug", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries = append(s.Entries, s.Entries[0]) }, domain.SelectionInvalid},
		{"invalid effort", func(s *Snapshot, c *Scope, n *uint64, r *Request) { r.Effort = "max" }, domain.SelectionUnsupported},
		{"archived default", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries[0].Archived = true }, domain.SelectionUnavailable},
		{"hidden explicit", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries[0].Hidden = true }, domain.SelectionUnavailable},
		{"text only image requirement", func(s *Snapshot, c *Scope, n *uint64, r *Request) { r.Requirements.Image = true }, domain.SelectionUnsupported},
		{"unknown tools requirement", func(s *Snapshot, c *Scope, n *uint64, r *Request) {
			r.Slug = "vision"
			r.Effort = "adaptive"
			r.Requirements.Tools = true
		}, domain.SelectionUnsupported},
		{"plan api mismatch", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Scope.Route.Billing = API; *c = s.Scope }, domain.SelectionInvalid},
		{"catalogue is not capability evidence", func(s *Snapshot, c *Scope, n *uint64, r *Request) {
			s.Entries[0].Capabilities.Provenance = string(SIWC)
		}, domain.SelectionInvalid},
		{"undeclared default", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries[0].DefaultEffort = "high" }, domain.SelectionInvalid},
		{"duplicate effort", func(s *Snapshot, c *Scope, n *uint64, r *Request) {
			s.Entries[0].Efforts = append(s.Entries[0].Efforts, "careful")
		}, domain.SelectionInvalid},
		{"empty capability state", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Entries[0].Capabilities.Text = "" }, domain.SelectionInvalid},
		{"effort without explicit model", func(s *Snapshot, c *Scope, n *uint64, r *Request) { r.Slug = "" }, domain.SelectionInvalid},
		{"wrong source", func(s *Snapshot, c *Scope, n *uint64, r *Request) { s.Source = AppServer }, domain.SelectionInvalid},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture()
			current := s.Scope
			now := uint64(150)
			r := Request{
				Slug:         "text",
				Effort:       "careful",
				Requirements: Requirements{Text: true},
			}
			tc.mutate(&s, &current, &now, &r)
			_, err := Resolve(s, current, now, r)
			requireCode(t, err, tc.code)
		})
	}
}

func cloneSnapshot(s Snapshot) Snapshot {
	s.Entries = append([]Entry(nil), s.Entries...)
	for i := range s.Entries {
		s.Entries[i].Efforts = append([]string(nil), s.Entries[i].Efforts...)
	}
	return s
}

func TestRecheckDoesNotRetargetRunningBinding(t *testing.T) {
	s := fixture()
	r, err := Resolve(s, s.Scope, 150, Request{
		Slug:         "text",
		Effort:       "careful",
		Requirements: Requirements{Text: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	original := r.Pin()
	if err := RecheckBeforeStart(r, s, s.Scope, 151); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*Snapshot)
		code   domain.SelectionCode
	}{
		{"capability revision", func(s *Snapshot) { s.Entries[0].Capabilities.Revision = "product-v2" }, domain.SelectionChanged},
		{"capability value", func(s *Snapshot) { s.Entries[0].Capabilities.Image = Yes }, domain.SelectionChanged},
		{"catalogue epoch", func(s *Snapshot) { s.Epoch++ }, domain.SelectionChanged},
		{"catalogue revision", func(s *Snapshot) { s.Revision = "r2" }, domain.SelectionChanged},
		{"effort removed", func(s *Snapshot) { s.Entries[0].Efforts = []string{"balanced"} }, domain.SelectionUnsupported},
		{"account", func(s *Snapshot) { s.Scope.AccountID = "account-b" }, domain.SelectionWrongScope},
	} {
		t.Run(tc.name, func(t *testing.T) {
			next := cloneSnapshot(s)
			tc.change(&next)
			requireCode(t, RecheckBeforeStart(r, next, next.Scope, 151), tc.code)
			if r.Pin() != original {
				t.Fatal("running binding mutated")
			}
		})
	}
	pinCopy := r.Pin()
	pinCopy.Model = "other"
	if r.Pin() != original {
		t.Fatal("Pin exposed mutable storage")
	}
	if err := RecheckBeforeStart(Resolved{}, s, s.Scope, 151); err == nil {
		t.Fatal("empty binding authorized")
	}
}

func TestNonUniversalEffortAndUnknownCatalogue(t *testing.T) {
	s := fixture()
	s.Entries[0].DefaultEffort = ""
	_, err := Resolve(s, s.Scope, 150, Request{Slug: "text"})
	requireCode(t, err, domain.SelectionUnsupported)
	s.Entries[0].Efforts = nil
	s.Entries[0].Capabilities = Capabilities{
		Text:  Unknown,
		Image: Unknown,
		Tools: Unknown,
	}
	_, err = Resolve(s, s.Scope, 150, Request{
		Slug:         "text",
		Requirements: Requirements{Text: true},
	})
	requireCode(t, err, domain.SelectionUnsupported)
	r, err := Resolve(s, s.Scope, 150, Request{Slug: "text"})
	if err != nil || r.Pin().Effort != "" {
		t.Fatalf("effortless catalogue: %+v %v", r.Pin(), err)
	}
}

func TestCapturedSelectionSurvivesRequestAndCatalogueMutation(t *testing.T) {
	s := fixture()
	request := Request{
		Preferences:  []Preference{{"text", "careful"}, {"vision", "adaptive"}},
		Requirements: Requirements{Text: true},
	}
	resolved, err := Resolve(s, s.Scope, 150, request)
	if err != nil {
		t.Fatal(err)
	}
	pin, capabilities := resolved.Pin(), resolved.Capabilities()
	request.Preferences[0] = Preference{"vision", "adaptive"}
	request.Requirements.Tools = true
	s.Entries[0].Efforts[1] = "adaptive"
	s.Entries[0].Slug = "replacement"
	s.Entries[0].Capabilities.Text = No
	if resolved.Pin() != pin || resolved.Capabilities() != capabilities {
		t.Fatal("caller mutation retargeted a captured selection")
	}
	if err := RecheckBeforeStart(resolved, fixture(), pinScope(pin), 151); err != nil {
		t.Fatalf("captured requirements changed with the request: %v", err)
	}
}

func pinScope(p Pin) Scope {
	return Scope{
		Route:     p.Route,
		AccountID: p.AccountID,
	}
}

func TestRevocationReconnectNeverReplacesCapturedBinding(t *testing.T) {
	s := fixture()
	resolved, err := Resolve(s, s.Scope, 150, Request{
		Slug:         "text",
		Effort:       "careful",
		Requirements: Requirements{Text: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	original := resolved.Pin()
	revoked := cloneSnapshot(s)
	revoked.Entries = revoked.Entries[1:]
	requireCode(t, RecheckBeforeStart(resolved, revoked, revoked.Scope, 151), domain.SelectionUnavailable)
	reconnected := cloneSnapshot(s)
	reconnected.Epoch++
	reconnected.Revision = "reconnected"
	requireCode(t, RecheckBeforeStart(resolved, reconnected, reconnected.Scope, 151), domain.SelectionChanged)
	newSelection, err := Resolve(reconnected, reconnected.Scope, 151, Request{
		Slug:         "text",
		Effort:       "careful",
		Requirements: Requirements{Text: true},
	})
	if err != nil || newSelection.Pin() == original {
		t.Fatalf("reconnect did not create an independent selection: %+v, %v", newSelection.Pin(), err)
	}
	if resolved.Pin() != original {
		t.Fatal("revocation or reconnect replaced the running binding")
	}
}

func TestExplicitChoiceRejectionsDoNotUseEligiblePreferences(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*Snapshot, *Request)
		code   domain.SelectionCode
	}{
		{"absent", func(s *Snapshot, r *Request) { r.Slug = "absent" }, domain.SelectionUnavailable},
		{"hidden", func(s *Snapshot, r *Request) { s.Entries[0].Hidden = true }, domain.SelectionUnavailable},
		{"archived", func(s *Snapshot, r *Request) { s.Entries[0].Archived = true }, domain.SelectionUnavailable},
		{"effort refused", func(s *Snapshot, r *Request) { r.Effort = "unadvertised" }, domain.SelectionUnsupported},
		{"capability refused", func(s *Snapshot, r *Request) { r.Requirements.Image = true }, domain.SelectionUnsupported},
		{"unknown capability", func(s *Snapshot, r *Request) { s.Entries[0].Capabilities.Text = Unknown }, domain.SelectionUnsupported},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := fixture()
			r := Request{
				Slug:         "text",
				Effort:       "careful",
				Preferences:  []Preference{{"vision", "adaptive"}},
				Requirements: Requirements{Text: true},
			}
			tc.change(&s, &r)
			resolved, err := Resolve(s, s.Scope, 150, r)
			requireCode(t, err, tc.code)
			if resolved != (Resolved{}) {
				t.Fatalf("rejected choice produced a fallback binding: %+v", resolved.Pin())
			}
		})
	}
}

func TestPreferenceOrderIsIndependentOfCatalogueOrder(t *testing.T) {
	rng := rand.New(rand.NewSource(71))
	for i := 0; i < 256; i++ {
		s := fixture()
		prefs := []Preference{{"absent", ""}, {"text", "careful"}, {"vision", "adaptive"}}
		rng.Shuffle(len(s.Entries), func(i, j int) { s.Entries[i], s.Entries[j] = s.Entries[j], s.Entries[i] })
		rng.Shuffle(len(prefs), func(i, j int) { prefs[i], prefs[j] = prefs[j], prefs[i] })
		want := ""
		for _, p := range prefs {
			if p.Slug != "absent" {
				want = p.Slug
				break
			}
		}
		resolved, err := Resolve(s, s.Scope, 150, Request{
			Preferences:  prefs,
			Requirements: Requirements{Text: true},
		})
		if err != nil || resolved.Pin().Model != want {
			t.Fatalf("iteration %d: preference order %v selected %+v: %v", i, prefs, resolved.Pin(), err)
		}
	}
}

func TestCompatibilityTruthTablePreservesUnknowns(t *testing.T) {
	states := []Knowledge{No, Unknown, Yes}
	for _, text := range states {
		for _, image := range states {
			for _, tools := range states {
				c := Capabilities{
					Text:  text,
					Image: image,
					Tools: tools,
				}
				for mask := 0; mask < 8; mask++ {
					r := Requirements{
						Text:  mask&1 != 0,
						Image: mask&2 != 0,
						Tools: mask&4 != 0,
					}
					want := Yes
					for index, value := range []Knowledge{text, image, tools} {
						if mask&(1<<index) == 0 {
							continue
						}
						if value == No {
							want = No
							break
						}
						if value == Unknown {
							want = Unknown
						}
					}
					if got := Compatible(c, r); got != want {
						t.Fatalf("capabilities %+v requirements %+v = %q, want %q", c, r, got, want)
					}
				}
			}
		}
	}
}
