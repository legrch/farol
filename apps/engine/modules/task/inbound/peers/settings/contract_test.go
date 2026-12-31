package settings_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/policy"
	"github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	settingsapi "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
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

type identityPolicy struct{ service *policy.Service }

func (p identityPolicy) IdentifyTaskPolicy(raw []byte) (capability.TaskSettingsPolicyIdentity, error) {
	identity, err := p.service.Identity(context.Background(), policy.IdentityQuery{Config: raw})
	if err != nil {
		return capability.TaskSettingsPolicyIdentity{}, err
	}
	switch identity.Status {
	case policy.Ready:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyValid, SHA256: identity.ConfigSHA256}, nil
	case policy.ConfigMissing:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyMissing}, nil
	case policy.ConfigInvalid:
		return capability.TaskSettingsPolicyIdentity{Kind: capability.TaskSettingsPolicyInvalid}, nil
	default:
		return capability.TaskSettingsPolicyIdentity{}, errors.New("unavailable")
	}
}
func model() capability.TaskSettingsPolicyIdentityResolver {
	return identityPolicy{policy.New(policyclient.JSONDecoder{}, policyclient.SHA256Digester{}, []string{"codex"})}
}
func failure(t *testing.T, c *settingsapi.Contract, ctx context.Context, in settingsapi.Request, code string) {
	t.Helper()
	out, err := c.Compare(ctx, in)
	f, ok := err.(*settingsapi.Failure)
	if out != nil || !ok || f.Code != code || err.Error() != code {
		t.Fatalf("out=%+v err=%v, want %s", out, err, code)
	}
}
func TestContractCopyAndIndependentResponses(t *testing.T) {
	before, candidate := []byte("before"), []byte("candidate")
	d := &decoder{}
	c := settingsapi.New(settings.New(d, model(), settingsclient.JSONComparator{}))
	out, err := c.Compare(context.Background(), settingsapi.Request{Before: before, Candidate: candidate})
	if err != nil || out == nil || out.Changed || d.calls != 2 || string(before) != "before" || string(candidate) != "candidate" {
		t.Fatalf("%+v %v", out, err)
	}
	out.Changed = true
	out, err = c.Compare(context.Background(), settingsapi.Request{Before: before, Candidate: candidate})
	if err != nil || out.Changed {
		t.Fatal("retained response state")
	}
	// Copy both fields before invoking any application port. This synchronous
	// hook changes the original candidate after request capture.
	candidate = []byte(`{"status":"settings-invalid"}`)
	d.calls = 0
	d.seen = nil
	d.hook = func() { candidate[0] = 'x' }
	out, err = c.Compare(context.Background(), settingsapi.Request{Before: []byte("before"), Candidate: candidate})
	if err != nil || out.Changed || len(d.seen) != 2 || d.seen[1] != `{"status":"settings-invalid"}` {
		t.Fatal("request alias escaped")
	}
}
func TestContractRefusesWithoutResponse(t *testing.T) {
	in := settingsapi.Request{Before: []byte(`{"status":"settings-invalid"}`), Candidate: []byte(`{"status":"settings-invalid"}`)}
	c := settingsapi.New(settings.New(settingsclient.JSONDecoder{}, model(), settingsclient.JSONComparator{}))
	failure(t, nil, context.Background(), in, settings.Unavailable)
	failure(t, settingsapi.New(nil), context.Background(), in, settings.Unavailable)
	failure(t, c, nil, in, settings.Unavailable)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	failure(t, c, ctx, in, settings.Unavailable)
	for _, raw := range [][]byte{nil, []byte(`null`), []byte(`{"status":"settings-invalid","extra":true}`), []byte(strings.Repeat(" ", settings.MaxSnapshotBytes+1))} {
		failure(t, c, context.Background(), settingsapi.Request{Before: raw, Candidate: in.Candidate}, settings.Invalid)
		failure(t, c, context.Background(), settingsapi.Request{Before: in.Before, Candidate: raw}, settings.Invalid)
	}
	ctx, cancel = context.WithCancel(context.Background())
	d := &decoder{hook: cancel}
	failure(t, settingsapi.New(settings.New(d, model(), settingsclient.JSONComparator{})), ctx, in, settings.Unavailable)
	if d.calls != 1 {
		t.Fatal("continued after cancellation")
	}
	d = &decoder{err: errors.New("private settings path")}
	failure(t, settingsapi.New(settings.New(d, model(), settingsclient.JSONComparator{})), context.Background(), in, settings.Invalid)
}

func TestContractRefusesTypedNilService(t *testing.T) {
	var missing *settings.Service
	raw := []byte(`{"status":"settings-invalid"}`)
	failure(t, settingsapi.New(missing), context.Background(), settingsapi.Request{Before: raw, Candidate: raw}, settings.Unavailable)
}
