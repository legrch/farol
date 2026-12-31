package settings_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	modelapp "github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	app "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	contract "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	policy "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	native "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

type decoder struct {
	calls int
	seen  []string
	hook  func()
	err   error
}

func (d *decoder) Decode(raw []byte) (client.TaskCurrentSettingsFacts, error) {
	d.calls++
	d.seen = append(d.seen, string(raw))
	if d.hook != nil {
		d.hook()
	}
	if len(raw) > 0 {
		raw[0] = 'x'
	}
	return client.TaskCurrentSettingsFacts{Status: "settings-invalid"}, d.err
}

type identityPolicy struct{ service *modelapp.Service }

func (p identityPolicy) IdentifyTaskPolicy(raw []byte) (capability.TaskSettingsPolicyIdentity, error) {
	identity, err := p.service.Identity(context.Background(), modelapp.IdentityQuery{Config: raw})
	if err != nil {
		return capability.TaskSettingsPolicyIdentity{}, err
	}
	switch identity.Status {
	case modelapp.Ready:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyValid, SHA256: identity.ConfigSHA256}, nil
	case modelapp.ConfigMissing:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyMissing}, nil
	case modelapp.ConfigInvalid:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyInvalid}, nil
	default:
		return capability.TaskSettingsPolicyIdentity{}, errors.New("unavailable")
	}
}
func model() capability.TaskSettingsPolicyIdentityResolver {
	return identityPolicy{modelapp.New(policy.JSONDecoder{}, policy.SHA256Digester{}, []string{"codex"})}
}
func failure(t *testing.T, c *contract.Contract, ctx context.Context, in contract.Request, code string) {
	t.Helper()
	out, err := c.Compare(ctx, in)
	f, ok := err.(*contract.Failure)
	if out != nil || !ok || f.Code != code || err.Error() != code {
		t.Fatalf("out=%+v err=%v, want %s", out, err, code)
	}
}
func TestContractCopyAndIndependentResponses(t *testing.T) {
	before, candidate := []byte("before"), []byte("candidate")
	d := &decoder{}
	c := contract.New(app.New(d, model(), native.JSONComparator{}))
	out, err := c.Compare(context.Background(), contract.Request{Before: before, Candidate: candidate})
	if err != nil || out == nil || out.Changed || d.calls != 2 || string(before) != "before" || string(candidate) != "candidate" {
		t.Fatalf("%+v %v", out, err)
	}
	out.Changed = true
	out, err = c.Compare(context.Background(), contract.Request{Before: before, Candidate: candidate})
	if err != nil || out.Changed {
		t.Fatal("retained response state")
	}
	// Copy both fields before invoking any application port. This synchronous
	// hook changes the original candidate after request capture.
	candidate = []byte(`{"status":"settings-invalid"}`)
	d.calls = 0
	d.seen = nil
	d.hook = func() { candidate[0] = 'x' }
	out, err = c.Compare(context.Background(), contract.Request{Before: []byte("before"), Candidate: candidate})
	if err != nil || out.Changed || len(d.seen) != 2 || d.seen[1] != `{"status":"settings-invalid"}` {
		t.Fatal("request alias escaped")
	}
}
func TestContractRefusesWithoutResponse(t *testing.T) {
	in := contract.Request{Before: []byte(`{"status":"settings-invalid"}`), Candidate: []byte(`{"status":"settings-invalid"}`)}
	c := contract.New(app.New(native.JSONDecoder{}, model(), native.JSONComparator{}))
	failure(t, nil, context.Background(), in, app.Unavailable)
	failure(t, contract.New(nil), context.Background(), in, app.Unavailable)
	failure(t, c, nil, in, app.Unavailable)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	failure(t, c, ctx, in, app.Unavailable)
	for _, raw := range [][]byte{nil, []byte(`null`), []byte(`{"status":"settings-invalid","extra":true}`), []byte(strings.Repeat(" ", app.MaxSnapshotBytes+1))} {
		failure(t, c, context.Background(), contract.Request{Before: raw, Candidate: in.Candidate}, app.Invalid)
		failure(t, c, context.Background(), contract.Request{Before: in.Before, Candidate: raw}, app.Invalid)
	}
	ctx, cancel = context.WithCancel(context.Background())
	d := &decoder{hook: cancel}
	failure(t, contract.New(app.New(d, model(), native.JSONComparator{})), ctx, in, app.Unavailable)
	if d.calls != 1 {
		t.Fatal("continued after cancellation")
	}
	d = &decoder{err: errors.New("private settings path")}
	failure(t, contract.New(app.New(d, model(), native.JSONComparator{})), context.Background(), in, app.Invalid)
}

func TestContractRefusesTypedNilService(t *testing.T) {
	var missing *app.Service
	raw := []byte(`{"status":"settings-invalid"}`)
	failure(t, contract.New(missing), context.Background(), contract.Request{Before: raw, Candidate: raw}, app.Unavailable)
}
