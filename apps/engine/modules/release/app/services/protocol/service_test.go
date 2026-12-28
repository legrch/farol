package protocol

import (
	"context"
	"errors"
	"fmt"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	inputapp "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
	"strings"
	"testing"
)

type parserFunc func(context.Context, []byte) (release.HelperRequest, error)

func (f parserFunc) Parse(ctx context.Context, b []byte) (release.HelperRequest, error) {
	return f(ctx, b)
}

type codecFixture struct {
	handoff      func(client.HelperHandoffFrame) ([]byte, error)
	continuation func([]byte) (client.HelperContinueFrame, error)
}

func (c codecFixture) Handoff(f client.HelperHandoffFrame) ([]byte, error) { return c.handoff(f) }
func (c codecFixture) Continue(b []byte) (client.HelperContinueFrame, error) {
	return c.continuation(b)
}

func requestFixture() release.HelperRequest {
	location := "shared"
	return release.HelperRequest{Schema: "farol.installed-update/1", Action: "apply", Home: "/fixture/home", OperationID: strings.Repeat("a", 32),
		Source: release.HelperBuild{Digest: strings.Repeat("b", 64), Version: "0.2.7", BuildID: strings.Repeat("c", 64)},
		Target: release.HelperBuild{Digest: strings.Repeat("d", 64), Version: "0.2.8", BuildID: strings.Repeat("e", 64)},
		PID:    2345, ProcessStart: "Thu Oct 15 12:34:56 2026", WaitSeconds: 30, Relaunch: true, InstallLocation: &location,
		Predecessor:   &release.HelperPredecessor{Kind: "confirmed_closed", StartedAt: "2026-10-15T12:00:00Z", LastQuitSHA256: strings.Repeat("f", 64), StateIdentity: release.HelperIdentity{Device: "1", Inode: "2"}},
		LeaseIdentity: &release.HelperIdentity{Device: "1", Inode: "3"}}
}

func bindFixture(t *testing.T, r release.HelperRequest, c client.HelperProtocolCodec) *Service {
	t.Helper()
	s, err := Bind(context.Background(), []byte("captured input"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil }), Codecs{Protocol: c})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func requireFailure(t *testing.T, err error, code string, isInternal bool) {
	t.Helper()
	var f *Failure
	if !errors.As(err, &f) || f == nil || f.Code != code || f.Internal != isInternal {
		t.Fatalf("failure=%#v (%v), want %s internal=%t", f, err, code, isInternal)
	}
}

func TestBindReusesInputOwnerAndKeepsOriginalSnapshot(t *testing.T) {
	r := requestFixture()
	input := []byte("original request")
	parser := parserFunc(func(_ context.Context, b []byte) (release.HelperRequest, error) {
		if string(b) != "original request" {
			t.Fatal("wrong captured request")
		}
		b[0] = 'X'
		return r, nil
	})
	var captured client.HelperHandoffFrame
	output := []byte("encoded")
	s, err := Bind(context.Background(), input, parser, Codecs{Protocol: codecFixture{handoff: func(f client.HelperHandoffFrame) ([]byte, error) {
		captured = f
		f.Correlation.Predecessor.Kind = "mutated adapter"
		return output, nil
	}}})
	if err != nil || string(input) != "original request" {
		t.Fatal("binding retained parser input alias", err)
	}
	original := copyRequest(r)
	r.Predecessor.Kind = "mutated parser"
	r.LeaseIdentity.Inode = "999"
	*r.InstallLocation = "legacy"
	frame, err := handoff(s, context.Background(), ClosedPredecessorReady, nil)
	if err != nil || captured.Schema != HandoffSchema || captured.Phase != ClosedPredecessorReady || captured.Correlation.OperationID != original.OperationID || captured.Correlation.LeaseIdentity.Inode != original.LeaseIdentity.Inode {
		t.Fatal("binding drifted", captured, err)
	}
	output[0] = 'X'
	if string(frame) != "encoded" {
		t.Fatal("frame aliases adapter output")
	}
	got, err := boundRequest(s, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Predecessor.Kind != original.Predecessor.Kind || got.LeaseIdentity.Inode != original.LeaseIdentity.Inode || *got.InstallLocation != *original.InstallLocation {
		t.Fatal("request aliases parser or frame", got)
	}
	got.Predecessor.Kind = "mutated caller"
	got.LeaseIdentity.Inode = "1000"
	*got.InstallLocation = "elsewhere"
	again, _ := boundRequest(s, context.Background())
	if again.Predecessor.Kind != original.Predecessor.Kind || again.LeaseIdentity.Inode != original.LeaseIdentity.Inode || *again.InstallLocation != *original.InstallLocation {
		t.Fatal("request accessor leaked owner state")
	}
}

func TestHandoffPhasePolicyMatchesExistingObserver(t *testing.T) {
	for _, closed := range []bool{false, true} {
		for _, action := range []string{"apply", "recover"} {
			for _, relaunch := range []bool{false, true} {
				r := requestFixture()
				r.Action = action
				r.Relaunch = relaunch
				if !closed {
					r.Predecessor = nil
					r.LeaseIdentity = nil
				}
				s := bindFixture(t, r, codecFixture{handoff: func(client.HelperHandoffFrame) ([]byte, error) { return []byte("frame"), nil }})
				for _, phase := range []string{WaitingForExit, ClosedPredecessorReady, Refused, "unknown"} {
					code := "input"
					var errorCode *string
					if phase == Refused {
						errorCode = &code
					}
					out, err := handoff(s, context.Background(), phase, errorCode)
					valid := phase == Refused || phase == ClosedPredecessorReady && closed || phase == WaitingForExit && !closed && (action != "recover" || relaunch)
					if valid {
						if err != nil || len(out) == 0 {
							t.Fatal("valid phase refused", closed, action, relaunch, phase, err)
						}
					} else {
						requireFailure(t, err, "handoff_phase", false)
						if out != nil {
							t.Fatal("invalid phase exposed frame")
						}
					}
				}
			}
		}
	}
	for _, code := range []string{"", strings.Repeat("a", 81), "Upper", "bad-code", "line\n", "é", "a.b"} {
		s := bindFixture(t, requestFixture(), codecFixture{})
		_, err := handoff(s, context.Background(), Refused, &code)
		requireFailure(t, err, "handoff_phase", false)
	}
	for _, code := range []string{"a", strings.Repeat("z", 80), "input_123"} {
		s := bindFixture(t, requestFixture(), codecFixture{handoff: func(f client.HelperHandoffFrame) ([]byte, error) {
			if f.Error == nil || *f.Error != code {
				t.Fatal("error code lost")
			}
			return []byte("frame"), nil
		}})
		if _, err := handoff(s, context.Background(), Refused, &code); err != nil {
			t.Fatal(err)
		}
	}
}

func TestContinuationComparesEveryOriginalField(t *testing.T) {
	edits := map[string]func(*client.HelperContinueFrame){
		"schema":         func(f *client.HelperContinueFrame) { f.Schema = "other" },
		"operation":      func(f *client.HelperContinueFrame) { f.Correlation.OperationID = "other" },
		"action":         func(f *client.HelperContinueFrame) { f.Correlation.Action = "recover" },
		"source digest":  func(f *client.HelperContinueFrame) { f.Correlation.Source.Digest = "other" },
		"source version": func(f *client.HelperContinueFrame) { f.Correlation.Source.Version = "other" },
		"source build":   func(f *client.HelperContinueFrame) { f.Correlation.Source.BuildID = "other" },
		"target digest":  func(f *client.HelperContinueFrame) { f.Correlation.Target.Digest = "other" },
		"target version": func(f *client.HelperContinueFrame) { f.Correlation.Target.Version = "other" },
		"target build":   func(f *client.HelperContinueFrame) { f.Correlation.Target.BuildID = "other" },
		"pid":            func(f *client.HelperContinueFrame) { f.Correlation.PID++ },
		"birth":          func(f *client.HelperContinueFrame) { f.Correlation.ProcessStart += " " },
		"missing proof":  func(f *client.HelperContinueFrame) { f.Correlation.Predecessor = nil },
		"missing lease":  func(f *client.HelperContinueFrame) { f.Correlation.LeaseIdentity = nil },
		"kind":           func(f *client.HelperContinueFrame) { f.Correlation.Predecessor.Kind = "other" },
		"started":        func(f *client.HelperContinueFrame) { f.Correlation.Predecessor.StartedAt += " " },
		"quit":           func(f *client.HelperContinueFrame) { f.Correlation.Predecessor.LastQuitSHA256 = "other" },
		"state device":   func(f *client.HelperContinueFrame) { f.Correlation.Predecessor.StateIdentity.Device = "9" },
		"state inode":    func(f *client.HelperContinueFrame) { f.Correlation.Predecessor.StateIdentity.Inode = "9" },
		"lease device":   func(f *client.HelperContinueFrame) { f.Correlation.LeaseIdentity.Device = "9" },
		"lease inode":    func(f *client.HelperContinueFrame) { f.Correlation.LeaseIdentity.Inode = "9" },
	}
	for name, edit := range edits {
		t.Run(name, func(t *testing.T) {
			r := requestFixture()
			s := bindFixture(t, r, codecFixture{continuation: func(raw []byte) (client.HelperContinueFrame, error) {
				f := client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)}
				edit(&f)
				return f, nil
			}})
			requireFailure(t, continuation(s, context.Background(), []byte("complete frame")), "continue_identity", false)
		})
	}
	r := requestFixture()
	s := bindFixture(t, r, codecFixture{continuation: func(raw []byte) (client.HelperContinueFrame, error) {
		return client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)}, nil
	}})
	for range 2 {
		if err := continuation(s, context.Background(), []byte("complete frame")); err != nil {
			t.Fatal("pure validation should be repeatable", err)
		}
	}
	r.Predecessor = nil
	r.LeaseIdentity = nil
	s = bindFixture(t, r, codecFixture{})
	requireFailure(t, continuation(s, context.Background(), []byte("frame")), "continue_identity", false)
}

func TestClosedErrorsBoundsAndCancellation(t *testing.T) {
	for _, code := range []string{"input", "acceptance", "canceled", "unavailable", "private adapter detail"} {
		_, err := Bind(context.Background(), []byte("raw"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
			return release.HelperRequest{}, &inputapp.Failure{Code: code}
		}), Codecs{Protocol: codecFixture{}})
		if code == "input" || code == "acceptance" || code == "canceled" {
			requireFailure(t, err, code, false)
		} else {
			requireFailure(t, err, "internal", true)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	_, err := Bind(ctx, []byte("raw"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { cancel(); return requestFixture(), nil }), Codecs{Protocol: codecFixture{}})
	requireFailure(t, err, "canceled", false)
	for _, size := range []int{0, 8193} {
		_, err := Bind(context.Background(), make([]byte, size), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
			t.Fatal("out of bounds parsed")
			return release.HelperRequest{}, nil
		}), Codecs{Protocol: codecFixture{}})
		requireFailure(t, err, "input", false)
	}
	for _, cause := range []error{client.ErrHelperSize, client.ErrHelperEncoding, errors.New("other detail")} {
		s := bindFixture(t, requestFixture(), codecFixture{handoff: func(client.HelperHandoffFrame) ([]byte, error) { return nil, cause }})
		_, err := handoff(s, context.Background(), ClosedPredecessorReady, nil)
		if cause == client.ErrHelperSize {
			requireFailure(t, err, "handoff_size", false)
		} else {
			requireFailure(t, err, "internal", true)
		}
	}
	for _, cause := range []error{client.ErrHelperSize, client.ErrHelperInput, errors.New("other detail")} {
		s := bindFixture(t, requestFixture(), codecFixture{continuation: func([]byte) (client.HelperContinueFrame, error) { return client.HelperContinueFrame{}, cause }})
		err := continuation(s, context.Background(), []byte("frame"))
		if cause == client.ErrHelperSize {
			requireFailure(t, err, "continue_size", false)
		} else if cause == client.ErrHelperInput {
			requireFailure(t, err, "continue_invalid", false)
		} else {
			requireFailure(t, err, "internal", true)
		}
	}
	for _, method := range []string{"handoff", "continue"} {
		ctx, cancel := context.WithCancel(context.Background())
		r := requestFixture()
		s := bindFixture(t, r, codecFixture{handoff: func(client.HelperHandoffFrame) ([]byte, error) { cancel(); return []byte("late"), nil }, continuation: func([]byte) (client.HelperContinueFrame, error) {
			cancel()
			return client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)}, nil
		}})
		if method == "handoff" {
			out, err := handoff(s, ctx, ClosedPredecessorReady, nil)
			requireFailure(t, err, "canceled", false)
			if out != nil {
				t.Fatal("late frame exposed")
			}
		} else {
			requireFailure(t, continuation(s, ctx, []byte("frame")), "canceled", false)
		}
	}
}

// The release updater's classification of a protocol failure, row for row the
// former boot cases: only a nil failure is unknown (Internal stays certain),
// and a non-internal failure is a clean refusal with its own code.
func TestFailureClassifiesForTheUpdater(t *testing.T) {
	var none *Failure
	for _, c := range []struct {
		name    string
		f       *Failure
		unknown bool
		code    string
		ok      bool
	}{
		{"refusal", &Failure{Code: "slot_binding_invalid"}, false, "slot_binding_invalid", true},
		{"internal", &Failure{Code: "internal", Internal: true}, false, "", false},
		{"typed-nil", none, true, "", false},
	} {
		phase, code, ok := c.f.UpdaterRefusal()
		if c.f.UpdaterUnknown() != c.unknown || code != c.code || ok != c.ok || (ok && phase != "refused") || (!ok && phase != "") {
			t.Fatalf("%s: unknown %v refusal %q %q %v", c.name, c.f.UpdaterUnknown(), phase, code, ok)
		}
	}
}

// binderCodec records which codec each bound method used.
type binderCodec struct {
	codecFixture
	client.HelperSenderCodec // what only the starting process asks
	used                     []string
}

func (c *binderCodec) Handoff(f client.HelperHandoffFrame) ([]byte, error) {
	c.used = append(c.used, "handoff")
	return c.codecFixture.Handoff(f)
}
func (c *binderCodec) SlotBinding(b client.HelperSlotBinding) ([]byte, error) {
	c.used = append(c.used, "slot")
	return []byte(b.OperationID), nil
}
func (c *binderCodec) Relaunch(h client.HelperRelaunchHint) ([]byte, error) {
	c.used = append(c.used, "relaunch")
	return []byte(h.OperationID + "/" + h.Phase), nil
}

// The Binder returns exactly what the bound Service returns with the same
// parser and codec, for every method, and never a typed-nil owner.
func TestBinderBindsTheOriginalServiceWithItsCodec(t *testing.T) {
	ctx := context.Background()
	r := requestFixture()
	r.Predecessor, r.LeaseIdentity = nil, nil
	parser := parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil })
	codec := &binderCodec{codecFixture: codecFixture{
		handoff: func(f client.HelperHandoffFrame) ([]byte, error) { return []byte(f.Phase + "\n"), nil },
		continuation: func([]byte) (client.HelperContinueFrame, error) {
			return client.HelperContinueFrame{}, errors.New("rejected")
		},
	}}
	bound, err := Binder{Parser: parser, Codec: codec}.Bind(ctx, []byte("captured input"))
	if err != nil || bound == nil {
		t.Fatal(bound, err)
	}
	service, err := Bind(ctx, []byte("captured input"), parser, Codecs{Protocol: codec, Slot: codec, Relaunch: codec})
	if err != nil {
		t.Fatal(err)
	}
	got, err := bound.Request(ctx)
	want, wantErr := boundRequest(service, ctx)
	if err != wantErr || got.OperationID != want.OperationID || got.Action != want.Action {
		t.Fatalf("request %+v %v", got, err)
	}
	frame, err := bound.BuildHandoff(ctx, WaitingForExit, nil)
	wantFrame, wantErr := handoff(service, ctx, WaitingForExit, nil)
	if string(frame) != string(wantFrame) || (err == nil) != (wantErr == nil) {
		t.Fatalf("handoff %q %v", frame, err)
	}
	codec.used = nil
	slot, err := bound.BuildSlotBinding(ctx)
	wantSlot, wantErr := slotBinding(service, ctx, codec)
	if string(slot) != string(wantSlot) || (err == nil) != (wantErr == nil) || len(codec.used) != 2 || codec.used[0] != codec.used[1] {
		t.Fatalf("slot %q %v used %v", slot, err, codec.used)
	}
	self := release.HelperSelfIdentity{PID: 4321, ProcessStart: "Mon Oct 19 12:00:00 2026"}
	codec.used = nil
	arguments, err := bound.BuildRelaunchArguments(ctx, "completed", self)
	wantArguments, wantErr := relaunch(service, ctx, "completed", self, codec)
	if strings.Join(arguments, " ") != strings.Join(wantArguments, " ") || (err == nil) != (wantErr == nil) || len(codec.used) != 2 || codec.used[0] != codec.used[1] {
		t.Fatalf("relaunch %q %v used %v", arguments, err, codec.used)
	}
	if err = bound.ValidateContinuation(ctx, []byte("{}")); err == nil {
		t.Fatal("rejected continuation accepted")
	}
	none, err := Binder{Parser: parser, Codec: codec}.Bind(ctx, nil)
	if none != nil {
		t.Fatal("a refused bind returned an owner")
	}
	requireFailure(t, err, "input", false)
}

func boundRequest(s *Service, ctx context.Context) (release.HelperRequest, error) {
	result, err := s.Request(ctx, RequestQuery{})
	if (result == nil) == (err == nil) {
		panic("request result and error disagree")
	}
	if err != nil {
		return release.HelperRequest{}, err
	}
	return result.Request, nil
}

func handoff(s *Service, ctx context.Context, phase string, code *string) ([]byte, error) {
	result, err := s.BuildHandoff(ctx, BuildHandoffQuery{Phase: phase, Code: code})
	if (result == nil) == (err == nil) {
		panic("handoff result and error disagree")
	}
	if err != nil {
		return nil, err
	}
	return result.Frame, nil
}

func continuation(s *Service, ctx context.Context, frame []byte) error {
	result, err := s.ValidateContinuation(ctx, ValidateContinuationQuery{Frame: frame})
	if (result == nil) == (err == nil) {
		panic("continuation result and error disagree")
	}
	return err
}

// slotBinding and relaunch put one codec fake on a copy of the bound owner.
func slotBinding(s *Service, ctx context.Context, codec client.HelperSlotBindingCodec) ([]byte, error) {
	with := *s
	with.slot = codec
	result, err := with.BuildSlotBinding(ctx, BuildSlotBindingQuery{})
	if (result == nil) == (err == nil) {
		panic("slot binding result and error disagree")
	}
	if err != nil {
		return nil, err
	}
	return result.Bytes, nil
}

func relaunch(s *Service, ctx context.Context, completion string, helper release.HelperSelfIdentity, codec client.HelperRelaunchCodec) ([]string, error) {
	with := *s
	with.relaunch = codec
	result, err := with.BuildRelaunchArguments(ctx, BuildRelaunchArgumentsQuery{Completion: completion, Helper: helper})
	if (result == nil) == (err == nil) {
		panic("relaunch result and error disagree")
	}
	if err != nil {
		return nil, err
	}
	return result.Arguments, nil
}

// The parser's refusal is matched only as the direct value it returns: a
// wrapped or joined one stays internal. A concurrent cancellation wins.
func TestBindClassifiesTheParserFailure(t *testing.T) {
	typed := func(code string) error { return &inputapp.Failure{Code: code} }
	for _, c := range []struct {
		name     string
		err      error
		code     string
		internal bool
	}{
		{"input", typed("input"), "input", false},
		{"acceptance", typed("acceptance"), "acceptance", false},
		{"canceled", typed("canceled"), "canceled", false},
		{"unavailable", typed("unavailable"), "internal", true},
		{"unknown", typed("private detail"), "internal", true},
		{"wrapped", fmt.Errorf("private: %w", typed("input")), "internal", true},
		{"joined", errors.Join(typed("input"), errors.New("private")), "internal", true},
		{"same input text", errors.New("input"), "internal", true},
		{"same acceptance text", errors.New("acceptance"), "internal", true},
		{"same canceled text", errors.New("canceled"), "internal", true},
		{"declined", declinedRefusal{"refused", false}, "internal", true},
		{"other phase", declinedRefusal{"applied", true}, "internal", true},
		{"nil", nil, "", false},
	} {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			s, err := Bind(ctx, []byte("raw"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) {
				if canceled {
					cancel()
				}
				return requestFixture(), c.err
			}), Codecs{Protocol: codecFixture{}})
			cancel()
			switch {
			case canceled:
				requireFailure(t, err, "canceled", false)
			case c.err != nil:
				requireFailure(t, err, c.code, c.internal)
			case err != nil || s == nil:
				t.Fatalf("%s: bound %v %v", c.name, s, err)
			}
			if (canceled || c.err != nil) && s != nil {
				t.Fatalf("%s: refused binding published", c.name)
			}
		}
	}
}

type codecRow struct {
	name string
	err  error
	code string
}

// codecRows are the shared rows of every codec site; known maps each error
// the site recognises to its refusal code. An empty code is internal.
func codecRows(known map[string]string) []codecRow {
	rows := []codecRow{}
	for _, sentinel := range []error{client.ErrHelperSize, client.ErrHelperInput, client.ErrHelperEncoding} {
		rows = append(rows, codecRow{sentinel.Error(), sentinel, known[sentinel.Error()]})
	}
	size := client.ErrHelperSize
	return append(rows,
		// Another value with a known text is not the codec's failure.
		codecRow{"same size text", errors.New("helper_protocol_size"), ""},
		codecRow{"same input text", errors.New("helper_protocol_input"), ""},
		codecRow{"unknown", errors.New("private adapter detail"), ""},
		codecRow{"wrapped", fmt.Errorf("private: %w", size), ""},
		codecRow{"joined", errors.Join(size, errors.New("private")), ""},
		codecRow{"nil", nil, ""})
}

func requireRow(t *testing.T, row codecRow, canceled bool, err error) {
	t.Helper()
	switch {
	case canceled:
		requireFailure(t, err, "canceled", false)
	case row.err == nil:
		if err != nil {
			t.Fatalf("%s: %v", row.name, err)
		}
	case row.code == "":
		requireFailure(t, err, "internal", true)
	default:
		requireFailure(t, err, row.code, false)
	}
}

func TestHandoffClassifiesTheCodecFailure(t *testing.T) {
	for _, row := range codecRows(map[string]string{"helper_protocol_size": "handoff_size"}) {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			s := bindFixture(t, requestFixture(), codecFixture{handoff: func(client.HelperHandoffFrame) ([]byte, error) {
				if canceled {
					cancel()
				}
				return []byte("frame"), row.err
			}})
			_, err := handoff(s, ctx, ClosedPredecessorReady, nil)
			cancel()
			requireRow(t, row, canceled, err)
		}
	}
}

func TestContinuationClassifiesTheCodecFailure(t *testing.T) {
	for _, row := range codecRows(map[string]string{"helper_protocol_size": "continue_size", "helper_protocol_input": "continue_invalid"}) {
		for _, canceled := range []bool{false, true} {
			ctx, cancel := context.WithCancel(context.Background())
			r := requestFixture()
			s := bindFixture(t, r, codecFixture{continuation: func([]byte) (client.HelperContinueFrame, error) {
				if canceled {
					cancel()
				}
				return client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)}, row.err
			}})
			err := continuation(s, ctx, []byte("frame"))
			cancel()
			requireRow(t, row, canceled, err)
		}
	}
}

// declinedRefusal names a known code without being a confirmed refusal.
type declinedRefusal struct {
	phase string
	valid bool
}

func (declinedRefusal) Error() string { return "input" }
func (r declinedRefusal) UpdaterRefusal() (phase, code string, ok bool) {
	return r.phase, "input", r.valid
}

type senderCodec struct {
	client.HelperSenderCodec
	encode func(client.HelperContinueFrame) ([]byte, error)
}

func (c senderCodec) EncodeContinue(f client.HelperContinueFrame) ([]byte, error) { return c.encode(f) }

func TestConfirmClosedRequiresTheExactOriginalAck(t *testing.T) {
	r := requestFixture()
	r.Relaunch = false
	ctx := t.Context()
	ack := "closed:" + r.OperationID + "\n"
	continuation := []byte("continue\n")
	calls := 0
	codec := codecFixture{
		handoff: func(f client.HelperHandoffFrame) ([]byte, error) {
			if f.Phase != ClosedPredecessorReady || f.Schema != HandoffSchema || f.Error != nil {
				t.Fatal("wrong expected ACK")
			}
			return []byte("closed:" + f.Correlation.OperationID + "\n"), nil
		},
		continuation: func(b []byte) (client.HelperContinueFrame, error) {
			if string(b) != "continue\n" {
				t.Fatal("wrong continuation")
			}
			return client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)}, nil
		},
	}
	sender := senderCodec{encode: func(f client.HelperContinueFrame) ([]byte, error) {
		calls++
		if f.Schema != ContinueSchema || !sameCorrelation(f.Correlation, correlation(r)) {
			t.Fatal("unbound continuation")
		}
		return continuation, nil
	}}
	bare := bindFixture(t, r, codec)
	if result, err := bare.ConfirmClosed(ctx, ConfirmClosedQuery{Frame: []byte(ack)}); result != nil {
		t.Fatal("continued without a sender codec")
	} else {
		requireFailure(t, err, "internal", true)
	}
	s, err := Bind(ctx, []byte("captured input"), parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil }), Codecs{Protocol: codec, Sender: sender})
	if err != nil {
		t.Fatal(err)
	}
	for _, other := range []string{"", ack + "\n", ack + ack, strings.TrimSpace(ack), "closed:" + strings.Repeat("b", 32) + "\n", "refused\n", strings.Repeat("x", 4097)} {
		if result, err := s.ConfirmClosed(ctx, ConfirmClosedQuery{Frame: []byte(other)}); err == nil || result != nil {
			t.Fatal("accepted other ACK")
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := s.ConfirmClosed(cancelled, ConfirmClosedQuery{Frame: []byte(ack)}); err == nil || calls != 0 {
		t.Fatal("encoded before confirmation")
	}
	result, err := s.ConfirmClosed(ctx, ConfirmClosedQuery{Frame: []byte(ack)})
	if err != nil || calls != 1 {
		t.Fatal(err)
	}
	continuation[0] = 'x'
	if string(result.Continuation) != "continue\n" {
		t.Fatal("aliased codec")
	}
}

type refusingCodec struct {
	*binderCodec
	code string
}

func (c refusingCodec) HandoffError([]byte) (string, error) {
	if c.code == "" {
		return "", errors.New("no code")
	}
	return c.code, nil
}

func (refusingCodec) RefusedTerminal(id, code string, data []byte) (updaterdomain.Outcome, error) {
	if string(data) != "terminal" {
		return updaterdomain.Outcome{}, errors.New("other line")
	}
	return updaterdomain.Outcome{Kind: updaterdomain.Refused, OperationID: id, Code: code}, nil
}

func TestConfirmLiveRequiresTheWholeFrame(t *testing.T) {
	r := requestFixture()
	r.Predecessor, r.LeaseIdentity = nil, nil
	frame := &binderCodec{codecFixture: codecFixture{handoff: func(f client.HelperHandoffFrame) ([]byte, error) {
		text := f.Phase + ":" + f.Correlation.OperationID
		if f.Error != nil {
			text += ":" + *f.Error
		}
		return []byte(text + "\n"), nil
	}}}
	bind := func(r release.HelperRequest, codec client.UpdaterCodec) (capability.LiveProtocol, error) {
		return Binder{Parser: parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil }), Codec: codec}.BindLive(t.Context(), []byte("input"))
	}
	waiting, refused := WaitingForExit+":"+r.OperationID+"\n", Refused+":"+r.OperationID+":process_identity\n"
	for _, tc := range []struct{ name, ack, extracted, code string }{
		{"waiting", waiting, "", ""},
		{"refused", refused, "process_identity", "process_identity"},
	} {
		s, err := bind(r, refusingCodec{frame, tc.extracted})
		if err != nil {
			t.Fatal(err)
		}
		if code, err := s.ConfirmLive(t.Context(), []byte(tc.ack)); err != nil || code != tc.code {
			t.Errorf("%s: %q %v", tc.name, code, err)
		}
		for name, other := range map[string]string{"empty": "", "cut": tc.ack[:len(tc.ack)-1], "twice": tc.ack + tc.ack, "large": strings.Repeat("x", 4097),
			"other operation": strings.Replace(tc.ack, r.OperationID, strings.Repeat("9", 32), 1)} {
			if _, err := s.ConfirmLive(t.Context(), []byte(other)); err == nil {
				t.Errorf("%s: accepted a frame that is %s", tc.name, name)
			}
		}
		cancelled, cancel := context.WithCancel(t.Context())
		cancel()
		if _, err := s.ConfirmLive(cancelled, []byte(tc.ack)); err == nil {
			t.Error("confirmed for a caller that left")
		}
	}
	s, _ := bind(r, refusingCodec{frame, "target_tree"})
	if _, err := s.ConfirmLive(t.Context(), []byte(refused)); err == nil {
		t.Error("the code was not bound to the frame")
	}
	if got, err := s.Refusal(t.Context(), "target_tree", []byte("terminal")); err != nil || got.OperationID != r.OperationID || got.Code != "target_tree" {
		t.Error(got, err)
	}
	for _, tc := range []struct{ code, data string }{{"", "terminal"}, {"not a code", "terminal"}, {"target_tree", ""}, {"target_tree", strings.Repeat("x", 4097)}, {"target_tree", "other"}} {
		if _, err := s.Refusal(t.Context(), tc.code, []byte(tc.data)); err == nil {
			t.Errorf("accepted %+v", tc)
		}
	}
	closed, recovering := requestFixture(), r
	recovering.Action = "recover"
	for _, r := range []release.HelperRequest{closed, recovering} {
		if s, err := bind(r, refusingCodec{frame, ""}); err == nil || s != nil {
			t.Error("bound a request that is not live")
		}
	}
}

// A closed request takes a refusal by the same whole frame, never its own
// acknowledgement and never another operation's.
func TestClosedRefusalRequiresTheWholeFrame(t *testing.T) {
	r := requestFixture()
	r.Relaunch = false
	codec := refusingCodec{&binderCodec{codecFixture: codecFixture{handoff: func(f client.HelperHandoffFrame) ([]byte, error) {
		if f.Correlation.Predecessor == nil || f.Correlation.LeaseIdentity == nil || f.Error == nil {
			t.Fatal("the refusal lost its closed correlation")
		}
		return []byte(f.Phase + ":" + f.Correlation.OperationID + ":" + *f.Error + "\n"), nil
	}}}, "process_identity"}
	s, err := Binder{Parser: parserFunc(func(context.Context, []byte) (release.HelperRequest, error) { return r, nil }), Codec: codec}.BindClosed(t.Context(), []byte("input"))
	if err != nil {
		t.Fatal(err)
	}
	frame := Refused + ":" + r.OperationID + ":process_identity\n"
	if code, err := s.Refused(t.Context(), []byte(frame)); err != nil || code != "process_identity" {
		t.Fatal(code, err)
	}
	for _, other := range []string{"", frame + frame, strings.Replace(frame, r.OperationID, strings.Repeat("9", 32), 1), strings.Replace(frame, Refused, ClosedPredecessorReady, 1), strings.Repeat("x", 4097)} {
		if code, err := s.Refused(t.Context(), []byte(other)); err == nil || code != "" {
			t.Errorf("accepted %.40q", other)
		}
	}
}
