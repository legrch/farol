// Package protocol binds existing helper frame values to one parsed
// request. It performs no IO, readiness publication, continuation admission or
// journal effect. The effect owner must still use its original one-shot channel.
package protocol

import (
	"bytes"
	"context"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/release/app/ports/client"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	updaterdomain "github.com/legrch/farol/apps/engine/modules/release/domain/updater"
)

const (
	HandoffSchema          = "farol.installed-update-handoff/1"
	ContinueSchema         = "farol.installed-update-continue/1"
	WaitingForExit         = "waiting_for_exit"
	ClosedPredecessorReady = "closed_predecessor_ready"
	Refused                = "refused"
)

// Internal keeps unexpected adapter failure distinct from a known refusal.
// Neither value settles an application effect or permits retry.
type Failure struct {
	Code     string
	Internal bool
}

func (f *Failure) Error() string { return f.Code }

// UpdaterUnknown classifies the failure for the release updater: only a nil
// failure is unknown; Internal stays certain (updaterdomain.Classified).
func (f *Failure) UpdaterUnknown() bool { return f == nil }

// UpdaterRefusal is a protocol refusal that is not internal
// (updaterdomain.ClassifiedRefusal).
func (f *Failure) UpdaterRefusal() (phase, code string, ok bool) {
	if f == nil || f.Internal {
		return "", "", false
	}
	return "refused", f.Code, true
}

func failure(code string) error { return &Failure{Code: code} }
func internal() error           { return &Failure{Code: "internal", Internal: true} }

// Codecs are the native encoders of one bound request. Protocol is required;
// an absent slot or relaunch encoder refuses only the operation that needs it.
type Codecs struct {
	Protocol client.HelperProtocolCodec
	Slot     client.HelperSlotBindingCodec
	Relaunch client.HelperRelaunchCodec
}

type Service struct {
	request  release.HelperRequest
	codec    client.HelperProtocolCodec
	slot     client.HelperSlotBindingCodec
	relaunch client.HelperRelaunchCodec
}

// Bind parses one captured request through the existing input owner. It retains
// independent optional values and no parser/input aliases. Trusted composition
// supplies non-panicking codec/parser ports without typed-nil implementations.
func Bind(ctx context.Context, input []byte, parser capability.HelperRequestParser, codecs Codecs) (*Service, error) {
	if ctx == nil || parser == nil || codecs.Protocol == nil {
		return nil, internal()
	}
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if len(input) < 1 || len(input) > 8192 {
		return nil, failure("input")
	}
	request, err := parser.Parse(ctx, append([]byte(nil), input...))
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if err != nil {
		// The assertion is direct: a wrapped or joined parser failure may
		// conceal another cause and stays internal.
		var code string
		if refusal, ok := err.(updaterdomain.ClassifiedRefusal); ok {
			if phase, known, valid := refusal.UpdaterRefusal(); valid && phase == "refused" {
				code = known
			}
		}
		switch code {
		case "input", "acceptance":
			return nil, failure(code)
		case "canceled":
			return nil, failure("canceled")
		default:
			return nil, internal()
		}
	}
	bound := &Service{request: copyRequest(request), codec: codecs.Protocol, slot: codecs.Slot, relaunch: codecs.Relaunch}
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	return bound, nil
}

func copyRequest(r release.HelperRequest) release.HelperRequest {
	if r.RelaunchPresentation != nil {
		v := *r.RelaunchPresentation
		r.RelaunchPresentation = &v
	}
	if r.Predecessor != nil {
		v := *r.Predecessor
		r.Predecessor = &v
	}
	if r.LeaseIdentity != nil {
		v := *r.LeaseIdentity
		r.LeaseIdentity = &v
	}
	if r.InstallLocation != nil {
		v := *r.InstallLocation
		r.InstallLocation = &v
	}
	return r
}

func (s *Service) ready(ctx context.Context) error {
	if s == nil || s.codec == nil || ctx == nil {
		return internal()
	}
	if ctx.Err() != nil {
		return failure("canceled")
	}
	return nil
}

type RequestQuery struct{}

type RequestResult struct{ Request release.HelperRequest }

// Request returns a value copy, not native custody or an effect capability.
func (s *Service) Request(ctx context.Context, _ RequestQuery) (*RequestResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	return &RequestResult{Request: copyRequest(s.request)}, nil
}

func correlation(request release.HelperRequest) client.HelperCorrelation {
	r := copyRequest(request)
	return client.HelperCorrelation{OperationID: r.OperationID, Action: r.Action, Source: r.Source, Target: r.Target, PID: r.PID, ProcessStart: r.ProcessStart, Predecessor: r.Predecessor, LeaseIdentity: r.LeaseIdentity, RelaunchPresentation: r.RelaunchPresentation}
}

// BuildHandoffQuery names the frame's phase; only a refusal carries a code.
type BuildHandoffQuery struct {
	Phase string
	Code  *string
}

type BuildHandoffResult struct{ Frame []byte }

// BuildHandoff prepares values only. The caller must obtain all actual custody,
// process, journal and readiness evidence before one channel Emit. Building a
// frame or receiving nil here never claims ACK delivery or grants normal Quit.
func (s *Service) BuildHandoff(ctx context.Context, query BuildHandoffQuery) (*BuildHandoffResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	phase, code := query.Phase, query.Code
	closed := s.request.Predecessor != nil
	switch phase {
	case WaitingForExit:
		if closed || code != nil || (s.request.Action == "recover" && !s.request.Relaunch) {
			return nil, failure("handoff_phase")
		}
	case ClosedPredecessorReady:
		if !closed || code != nil {
			return nil, failure("handoff_phase")
		}
	case Refused:
		if code == nil || !validCode(*code) {
			return nil, failure("handoff_phase")
		}
	default:
		return nil, failure("handoff_phase")
	}
	frame := client.HelperHandoffFrame{Schema: HandoffSchema, Phase: phase, Correlation: correlation(s.request)}
	if code != nil {
		v := *code
		frame.Error = &v
	}
	out, err := s.codec.Handoff(frame)
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if err != nil {
		// Identity, not errors.Is: only the codec's bare value is a known
		// refusal; wrapped and joined ones stay internal at every codec site.
		if err == client.ErrHelperSize {
			return nil, failure("handoff_size")
		}
		return nil, internal()
	}
	if len(out) > 4096 {
		return nil, failure("handoff_size")
	}
	if len(out) < 1 {
		return nil, internal()
	}
	frameBytes := append([]byte(nil), out...)
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	return &BuildHandoffResult{Frame: frameBytes}, nil
}

// ValidateContinuationQuery carries one complete channel frame.
type ValidateContinuationQuery struct{ Frame []byte }

// ValidateContinuationResult carries nothing: success is the whole validation.
type ValidateContinuationResult struct{}

// ValidateContinuation compares a complete EOF-sealed channel frame to this
// immutable request. It is repeatable value validation, not an effect admission
// or replay permit; the channel and existing journal owner consume the effect.
func (s *Service) ValidateContinuation(ctx context.Context, query ValidateContinuationQuery) (*ValidateContinuationResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	input := query.Frame
	if s.request.Predecessor == nil || s.request.LeaseIdentity == nil {
		return nil, failure("continue_identity")
	}
	if len(input) > 4096 {
		return nil, failure("continue_size")
	}
	if len(input) < 1 {
		return nil, failure("continue_invalid")
	}
	frame, err := s.codec.Continue(append([]byte(nil), input...))
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	if err != nil {
		if err == client.ErrHelperSize {
			return nil, failure("continue_size")
		}
		if err == client.ErrHelperInput {
			return nil, failure("continue_invalid")
		}
		return nil, internal()
	}
	if frame.Schema != ContinueSchema || !sameCorrelation(correlation(s.request), frame.Correlation) {
		return nil, failure("continue_identity")
	}
	if ctx.Err() != nil {
		return nil, failure("canceled")
	}
	return &ValidateContinuationResult{}, nil
}

func sameCorrelation(a, b client.HelperCorrelation) bool {
	if (a.RelaunchPresentation == nil) != (b.RelaunchPresentation == nil) || a.RelaunchPresentation != nil && *a.RelaunchPresentation != *b.RelaunchPresentation {
		return false
	}
	if a.OperationID != b.OperationID || a.Action != b.Action || a.Source != b.Source || a.Target != b.Target || a.PID != b.PID || a.ProcessStart != b.ProcessStart {
		return false
	}
	if (a.Predecessor == nil) != (b.Predecessor == nil) || (a.LeaseIdentity == nil) != (b.LeaseIdentity == nil) {
		return false
	}
	if a.Predecessor != nil && *a.Predecessor != *b.Predecessor {
		return false
	}
	return a.LeaseIdentity == nil || *a.LeaseIdentity == *b.LeaseIdentity
}

func validCode(s string) bool {
	if len(s) < 1 || len(s) > 80 || s[0] < 'a' || s[0] > 'z' {
		return false
	}
	for _, c := range s[1:] {
		if !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}

// Binder binds the release updater's requests with one parser and codec
// (capability.UpdaterProtocols).
type Binder struct {
	Parser capability.HelperRequestParser
	Codec  client.UpdaterCodec
}

var _ capability.UpdaterProtocols = Binder{}

// Bind returns the bound request's protocol owner; a typed-nil service is
// never returned as an owner.
func (b Binder) Bind(ctx context.Context, input []byte) (capability.UpdaterProtocol, error) {
	s, err := Bind(ctx, input, b.Parser, Codecs{Protocol: b.Codec, Slot: b.Codec, Relaunch: b.Codec})
	if s == nil {
		return nil, err
	}
	return bound{service: s}, err
}

// bound is capability.UpdaterProtocol over one original service.
type bound struct{ service *Service }

func (b bound) Request(ctx context.Context) (release.HelperRequest, error) {
	result, err := b.service.Request(ctx, RequestQuery{})
	if err != nil {
		return release.HelperRequest{}, err
	}
	return result.Request, nil
}

func (b bound) BuildSlotBinding(ctx context.Context) ([]byte, error) {
	result, err := b.service.BuildSlotBinding(ctx, BuildSlotBindingQuery{})
	if err != nil {
		return nil, err
	}
	return result.Bytes, nil
}

func (b bound) BuildHandoff(ctx context.Context, phase string, code *string) ([]byte, error) {
	result, err := b.service.BuildHandoff(ctx, BuildHandoffQuery{Phase: phase, Code: code})
	if err != nil {
		return nil, err
	}
	return result.Frame, nil
}

func (b bound) ValidateContinuation(ctx context.Context, input []byte) error {
	_, err := b.service.ValidateContinuation(ctx, ValidateContinuationQuery{Frame: input})
	return err
}

func (b bound) BuildRelaunchArguments(ctx context.Context, completion string, self release.HelperSelfIdentity) ([]string, error) {
	result, err := b.service.BuildRelaunchArguments(ctx, BuildRelaunchArgumentsQuery{Completion: completion, Helper: self})
	if err != nil {
		return nil, err
	}
	return result.Arguments, nil
}

// ContinueEncoder is the sender side of the existing helper protocol.
type ContinueEncoder interface {
	EncodeContinue(client.HelperContinueFrame) ([]byte, error)
}

type ConfirmClosedQuery struct{ Frame []byte }
type ConfirmClosedResult struct{ Continuation []byte }

// ConfirmClosed compares the complete EOF-sealed ACK with the original,
// immutable request. The caller must still check both leases, the original
// child and ready record, close the parent descriptors and send only once.
// No partial, refused, replayed-for-another-operation or late frame qualifies.
func (s *Service) ConfirmClosed(ctx context.Context, query ConfirmClosedQuery) (*ConfirmClosedResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	r := s.request
	if r.Action != "apply" || r.Relaunch || r.RelaunchPresentation != nil || r.Predecessor == nil || r.Predecessor.Kind != "confirmed_closed" || r.LeaseIdentity == nil || r.InstallLocation == nil || len(query.Frame) == 0 || len(query.Frame) > 4096 {
		return nil, failure("handoff_phase")
	}
	expected, err := s.BuildHandoff(ctx, BuildHandoffQuery{Phase: ClosedPredecessorReady})
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(expected.Frame, query.Frame) {
		return nil, failure("continue_identity")
	}
	encoder, ok := s.codec.(ContinueEncoder)
	if !ok {
		return nil, internal()
	}
	data, err := encoder.EncodeContinue(client.HelperContinueFrame{Schema: ContinueSchema, Correlation: correlation(r)})
	if err != nil {
		return nil, internal()
	}
	if _, err = s.ValidateContinuation(ctx, ValidateContinuationQuery{Frame: data}); err != nil {
		return nil, err
	}
	return &ConfirmClosedResult{Continuation: append([]byte(nil), data...)}, nil
}

type closedCodec interface {
	ContinueEncoder
	ClosedTerminal(string, []byte) (updaterdomain.Outcome, error)
}

// BindClosed requires both continuation and terminal framing before launch.
func (b Binder) BindClosed(ctx context.Context, input []byte) (capability.ClosedProtocol, error) {
	if _, ok := b.Codec.(closedCodec); !ok {
		return nil, internal()
	}
	s, err := Bind(ctx, input, b.Parser, Codecs{Protocol: b.Codec})
	if err != nil || s == nil {
		return nil, err
	}
	return bound{service: s}, nil
}

func (b bound) ConfirmClosed(ctx context.Context, ack []byte) ([]byte, error) {
	result, err := b.service.ConfirmClosed(ctx, ConfirmClosedQuery{Frame: ack})
	if err != nil {
		return nil, err
	}
	return result.Continuation, nil
}

func (b bound) Refused(ctx context.Context, ack []byte) (string, error) {
	if err := b.service.ready(ctx); err != nil {
		return "", err
	}
	codec, ok := b.service.codec.(liveCodec)
	if !ok || len(ack) == 0 || len(ack) > 4096 {
		return "", internal()
	}
	return b.service.refusal(ctx, codec, ack)
}

func (b bound) Terminal(ctx context.Context, data []byte) (updaterdomain.Outcome, error) {
	if err := b.service.ready(ctx); err != nil {
		return updaterdomain.Outcome{}, err
	}
	codec, ok := b.service.codec.(closedCodec)
	if !ok || len(data) == 0 || len(data) > 4096 {
		return updaterdomain.Outcome{}, internal()
	}
	return codec.ClosedTerminal(b.service.request.OperationID, append([]byte(nil), data...))
}

type liveCodec interface {
	HandoffError([]byte) (string, error)
	RefusedTerminal(operationID, code string, data []byte) (updaterdomain.Outcome, error)
}

// BindLive requires a request of a running desktop and the frames of a refusal.
func (b Binder) BindLive(ctx context.Context, input []byte) (capability.LiveProtocol, error) {
	if _, ok := b.Codec.(liveCodec); !ok {
		return nil, internal()
	}
	s, err := Bind(ctx, input, b.Parser, Codecs{Protocol: b.Codec})
	if err != nil || s == nil {
		return nil, err
	}
	if s.request.Action != "apply" || s.request.Predecessor != nil || s.request.LeaseIdentity != nil {
		return nil, failure("input")
	}
	return bound{service: s}, nil
}

type ConfirmLiveQuery struct{ Frame []byte }

// ConfirmLiveResult carries the code of a refusal; without one the helper waits.
type ConfirmLiveResult struct{ Code string }

// ConfirmLive compares the complete EOF-sealed ACK with the frames that the
// helper builds for this request. The code of a refusal is taken from the ACK,
// and the whole frame with that code still has to be the same.
func (s *Service) ConfirmLive(ctx context.Context, query ConfirmLiveQuery) (*ConfirmLiveResult, error) {
	if err := s.ready(ctx); err != nil {
		return nil, err
	}
	codec, ok := s.codec.(liveCodec)
	if !ok {
		return nil, internal()
	}
	if len(query.Frame) == 0 || len(query.Frame) > 4096 {
		return nil, failure("handoff_size")
	}
	waiting, err := s.BuildHandoff(ctx, BuildHandoffQuery{Phase: WaitingForExit})
	if err != nil {
		return nil, err
	}
	if bytes.Equal(waiting.Frame, query.Frame) {
		return &ConfirmLiveResult{}, nil
	}
	code, err := s.refusal(ctx, codec, query.Frame)
	if err != nil {
		return nil, err
	}
	return &ConfirmLiveResult{Code: code}, nil
}

// refusal is the code of a frame that refuses exactly this request.
func (s *Service) refusal(ctx context.Context, codec liveCodec, frame []byte) (string, error) {
	code, err := codec.HandoffError(append([]byte(nil), frame...))
	if err != nil || !validCode(code) {
		return "", failure("handoff_identity")
	}
	refused, err := s.BuildHandoff(ctx, BuildHandoffQuery{Phase: Refused, Code: &code})
	if err != nil {
		return "", err
	}
	if !bytes.Equal(refused.Frame, frame) {
		return "", failure("handoff_identity")
	}
	return code, nil
}

func (b bound) ConfirmLive(ctx context.Context, ack []byte) (string, error) {
	result, err := b.service.ConfirmLive(ctx, ConfirmLiveQuery{Frame: ack})
	if err != nil {
		return "", err
	}
	return result.Code, nil
}

func (b bound) Refusal(ctx context.Context, code string, data []byte) (updaterdomain.Outcome, error) {
	if err := b.service.ready(ctx); err != nil {
		return updaterdomain.Outcome{}, err
	}
	codec, ok := b.service.codec.(liveCodec)
	if !ok || !validCode(code) || len(data) == 0 || len(data) > 4096 {
		return updaterdomain.Outcome{}, internal()
	}
	return codec.RefusedTerminal(b.service.request.OperationID, code, append([]byte(nil), data...))
}
