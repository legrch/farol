package policy_test

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/domain/policy"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
)

func service() *policycap.Capability {
	return policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"browser"},
	})
}

func resolved(s *policycap.Capability, config, selection []byte) policy.Resolution {
	out, err := s.Resolve(context.Background(), capabilityport.ResolveParams{
		Config:    config,
		Selection: selection,
	})
	if err != nil {
		panic(err)
	}
	return out
}

func TestWireSemanticRefusals(t *testing.T) {
	for _, raw := range []string{
		strings.Replace(defaultPolicy, `"defaultHarness":"browser"`, `"defaultHarness":"missing"`, 1),
		strings.Replace(defaultPolicy, `"defaultEffort":"high"`, `"defaultEffort":""`, 1),
		strings.Replace(defaultPolicy, `"model":"fixture/future"`, `"model":""`, 1),
		strings.Replace(defaultPolicy, `"defaultModel":"small"`, `"defaultModel":"missing"`, 1),
		strings.Replace(defaultPolicy, `"future":{`, `"Bad":{`, 1),
		strings.Replace(defaultPolicy, `"small":{"model":"fixture/future"}`, `"__proto__":{"model":"fixture/future"}`, 1),
	} {
		if r := resolved(service(), []byte(raw), []byte(`{}`)); r.Status != policy.ConfigInvalid {
			t.Fatalf("accepted %s: %+v", raw, r)
		}
	}
	for _, raw := range []string{`{"harness":""}`, `{"model":""}`, `{"effort":""}`, `{"model":"toString"}`, `{"model":"__proto__"}`} {
		if r := resolved(service(), []byte(defaultPolicy), []byte(raw)); r.Status != policy.SelectionInvalid {
			t.Fatal(r)
		}
	}
	for _, name := range []string{"constructor", "tostring", "hasownproperty"} {
		own := fmt.Sprintf(`{"defaultHarness":%q,"harnesses":{%q:{"defaultModel":%q,"models":{%q:{"model":"fixture/own"}}}}}`, name, name, name, name)
		s := policycap.New(policycap.Deps{
			Decoder:   policyclient.JSONDecoder{},
			Digester:  policyclient.SHA256Digester{},
			Supported: []string{name},
		})
		if r := resolved(s, []byte(own), []byte(`{}`)); r.Status != policy.Ready || r.Selection.Harness != name || r.Selection.ModelAlias != name {
			t.Fatal(r)
		}
		if r := resolved(service(), []byte(defaultPolicy), []byte(fmt.Sprintf(`{"harness":%q}`, name))); r.Status != policy.HarnessMissing {
			t.Fatal(r)
		}
	}
}

func TestRawWhitespaceBounds(t *testing.T) {
	s := service()
	exactPolicy := defaultPolicy + strings.Repeat(" ", policy.MaxPolicyBytes-len(defaultPolicy))
	exactRequest := `{}` + strings.Repeat(" ", policy.MaxSelectionBytes-2)
	if r := resolved(s, []byte(exactPolicy), []byte(exactRequest)); r.Status != policy.Ready {
		t.Fatal(r)
	}
	if r := resolved(s, []byte(exactPolicy+" "), []byte(`{}`)); r.Status != policy.ConfigInvalid {
		t.Fatal(r)
	}
	if r := resolved(s, []byte(defaultPolicy), []byte(exactRequest+" ")); r.Status != policy.SelectionInvalid {
		t.Fatal(r)
	}
	if _, err := (policyclient.JSONDecoder{}).FindPolicy([]byte(exactPolicy + " ")); err == nil {
		t.Fatal("decoder policy bound bypassed")
	}
	if _, err := (policyclient.JSONDecoder{}).DecodeSelection([]byte(exactRequest + " ")); err == nil {
		t.Fatal("decoder request bound bypassed")
	}
}

func TestNativeAdaptersConcurrentAndIndependent(t *testing.T) {
	s := service()
	config := []byte(defaultPolicy)
	request := []byte(`{"effort":"future"}`)
	first := resolved(s, config, request)
	for i := range config {
		config[i] = ' '
	}
	for i := range request {
		request[i] = ' '
	}
	if first.Status != policy.Ready || *first.Selection.Effort != "future" || first.ConfigSHA256 != goldenSHA256 {
		t.Fatal(first)
	}
	var wg sync.WaitGroup
	for range 32 {
		wg.Go(func() {
			for range 20 {
				r := resolved(s, []byte(defaultPolicy), []byte(`{}`))
				if r.Status != policy.Ready || r.ConfigSHA256 != goldenSHA256 || *r.Selection.Effort != "medium" {
					t.Error(r)
					return
				}
				*r.Selection.Effort = "caller"
				r.Selection.Model = "caller"
			}
		})
	}
	wg.Wait()
}
