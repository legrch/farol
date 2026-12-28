package delivery

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	wire "github.com/legrch/farol/gen/desktop/v1"
	releasev1 "github.com/legrch/farol/gen/release/v1"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/invocation"
)

var errResult = errors.New("release_delivery_result_unknown")

const retained = "ReleaseDeliveryRetained"

var waiting = invocation.Call[wire.ReleaseDeliveryWait, *releasev1.DeliveryState]{
	Request: "ReleaseDeliveryWait", Response: "ReleaseDeliveryState", Ended: ended[wire.ReleaseDeliveryWait],
}

// Wait answers where the work is, at the latest at the deadline of the request.
func (s *Server) Wait(ctx context.Context, in *releasev1.DeliveryWait) (*releasev1.DeliveryState, error) {
	until, err := exchange.Deadline(in.GetDeadlineMillis())
	if err != nil {
		return nil, errRequest
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	at, err := s.works.Wait(ctx, work.WaitQuery{Work: in.GetWork()})
	if err != nil {
		return nil, err
	}
	return stateOf(at), nil
}

// written is the JSON of a result, which has the shape of its kind.
func written(result any) (json.RawMessage, error) {
	shape, value, err := shaped(result)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	if err := wire.Validate(shape, raw); err != nil {
		return nil, err
	}
	return raw, nil
}

// shaped names the shape of a result and spells the result in it.
func shaped(result any) (string, any, error) {
	switch r := result.(type) {
	case *owner.FindResult:
		found, err := foundOf(r.Candidate)
		return "ReleaseDeliveryFound", found, err
	case *owner.DownloadResult:
		return "ReleaseDeliveryStaged", wire.ReleaseDeliveryStaged{Handle: r.Handle, DownloadId: r.ID}, nil
	case *owner.RetainResult:
		return retained, wire.ReleaseDeliveryRetained{Record: r.Record}, nil
	case *owner.PrepareResult:
		return retained, wire.ReleaseDeliveryRetained{Record: r.Record}, nil
	case *owner.UnprepareResult:
		return retained, wire.ReleaseDeliveryRetained{Record: r.Record}, nil
	case *owner.LaunchResult:
		return "ReleaseDeliveryLaunched", wire.ReleaseDeliveryLaunched{Outcome: string(r.Outcome), Code: some(string(r.Code)), Reason: some(r.Reason), Record: some(r.Record)}, nil
	case *owner.SettleResult:
		return "ReleaseDeliverySettled", settledOf(r), nil
	case *sweep.NextResult:
		return "ReleaseDeliverySwept", sweptOf(r), nil
	case *owner.VerifyResult, *owner.DiscardResult, *owner.ReclaimResult:
		return "Empty", wire.Empty{}, nil
	}
	return "", nil, errResult
}

// stateOf is where the work is. A result that cannot be written, or that the
// desktop would not take, has failed: what it left on disk is not known by its
// answer.
func stateOf(at *work.WaitResult) *releasev1.DeliveryState {
	failure := at.Failure
	var result json.RawMessage
	if at.State == work.Done {
		var err error
		if result, err = written(at.Result); err != nil {
			failure = delivery.Uncertain(delivery.StagingUnknown)
		}
	}
	out := &releasev1.DeliveryState{State: string(at.State), Stage: some(string(at.Stage)), Result: result}
	if at.Stage != "" {
		received := uint64(at.Received)
		out.ReceivedBytes = &received
	}
	if failure != nil {
		code := string(failure.Code)
		out.State, out.Code, out.Unknown = string(work.Failed), &code, &failure.Unknown
		out.Reason = some(strings.ToValidUTF8(failure.Reason, "\uFFFD"))
		if failure.RetryAt > 0 {
			at := uint64(failure.RetryAt)
			out.RetryAt = &at
		}
	}
	return out
}
