package settings_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	policycap "github.com/legrch/farol/apps/engine/modules/task/app/capabilities/policy"
	capabilityport "github.com/legrch/farol/apps/engine/modules/task/app/ports/capability"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	settingssvc "github.com/legrch/farol/apps/engine/modules/task/app/services/settings"
	settingspeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/settings"
	policyclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/policy"
	settingsclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/settings"
)

type decoder struct {
	calls int
	seen  []string
	hook  func()
	err   error
}

func (d *decoder) Decode(raw []byte) (clientport.TaskCurrentSettingsFacts, error) {
	d.calls++
	d.seen = append(d.seen, string(raw))
	if d.hook != nil {
		d.hook()
	}
	if len(raw) > 0 {
		raw[0] = 'x'
	}
	return clientport.TaskCurrentSettingsFacts{Status: "settings-invalid"}, d.err
}

func model() capabilityport.TaskSettingsPolicyIdentityResolver {
	return policycap.New(policycap.Deps{
		Decoder:   policyclient.JSONDecoder{},
		Digester:  policyclient.SHA256Digester{},
		Supported: []string{"codex"},
	})
}
func failure(t *testing.T, c *settingspeer.Server, ctx context.Context, in settingspeer.Request, want error) {
	t.Helper()
	out, err := c.Compare(ctx, in)
	if out != nil || !errors.Is(err, want) {
		t.Fatalf("out=%+v err=%v, want %v", out, err, want)
	}
}
func TestContractCopyAndIndependentResponses(t *testing.T) {
	before, candidate := []byte("before"), []byte("candidate")
	d := &decoder{}
	c := settingspeer.New(settingssvc.New(d, model(), settingsclient.JSONComparator{}))
	out, err := c.Compare(context.Background(), settingspeer.Request{
		Before:    before,
		Candidate: candidate,
	})
	if err != nil || out == nil || out.Changed || d.calls != 2 || string(before) != "before" || string(candidate) != "candidate" {
		t.Fatalf("%+v %v", out, err)
	}
	out.Changed = true
	out, err = c.Compare(context.Background(), settingspeer.Request{
		Before:    before,
		Candidate: candidate,
	})
	if err != nil || out.Changed {
		t.Fatal("retained response state")
	}
	// Copy both fields before invoking any application port. This synchronous
	// hook changes the original candidate after request capture.
	candidate = []byte(`{"status":"settings-invalid"}`)
	d.calls = 0
	d.seen = nil
	d.hook = func() { candidate[0] = 'x' }
	out, err = c.Compare(context.Background(), settingspeer.Request{
		Before:    []byte("before"),
		Candidate: candidate,
	})
	if err != nil || out.Changed || len(d.seen) != 2 || d.seen[1] != `{"status":"settings-invalid"}` {
		t.Fatal("request alias escaped")
	}
}
func TestContractRefusesWithoutResponse(t *testing.T) {
	in := settingspeer.Request{
		Before:    []byte(`{"status":"settings-invalid"}`),
		Candidate: []byte(`{"status":"settings-invalid"}`),
	}
	c := settingspeer.New(settingssvc.New(settingsclient.JSONDecoder{}, model(), settingsclient.JSONComparator{}))
	failure(t, nil, context.Background(), in, settingspeer.ErrUnavailable)
	failure(t, settingspeer.New(nil), context.Background(), in, settingspeer.ErrUnavailable)
	failure(t, c, nil, in, settingspeer.ErrUnavailable)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	failure(t, c, ctx, in, settingspeer.ErrUnavailable)
	for _, raw := range [][]byte{nil, []byte(`null`), []byte(`{"status":"settings-invalid","extra":true}`), []byte(strings.Repeat(" ", settingssvc.MaxSnapshotBytes+1))} {
		failure(t, c, context.Background(), settingspeer.Request{
			Before:    raw,
			Candidate: in.Candidate,
		}, settingspeer.ErrInvalid)
		failure(t, c, context.Background(), settingspeer.Request{
			Before:    in.Before,
			Candidate: raw,
		}, settingspeer.ErrInvalid)
	}
	ctx, cancel = context.WithCancel(context.Background())
	d := &decoder{hook: cancel}
	failure(t, settingspeer.New(settingssvc.New(d, model(), settingsclient.JSONComparator{})), ctx, in, settingspeer.ErrUnavailable)
	if d.calls != 1 {
		t.Fatal("continued after cancellation")
	}
	d = &decoder{err: errors.New("private settings path")}
	failure(t, settingspeer.New(settingssvc.New(d, model(), settingsclient.JSONComparator{})), context.Background(), in, settingspeer.ErrInvalid)
}

func TestContractRefusesTypedNilService(t *testing.T) {
	missing := settingssvc.New(nil, nil, nil)
	missing = nil
	raw := []byte(`{"status":"settings-invalid"}`)
	failure(t, settingspeer.New(missing), context.Background(), settingspeer.Request{
		Before:    raw,
		Candidate: raw,
	}, settingspeer.ErrUnavailable)
}
