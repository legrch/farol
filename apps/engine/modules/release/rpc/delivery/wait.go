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

// written is the JSON of a result in the shape of its kind.
func written(result any) (json.RawMessage, error) {
	switch r := result.(type) {
	case *owner.FindResult:
		found, err := foundOf(r.Candidate)
		if err != nil {
			return nil, err
		}
		return json.Marshal(found)
	case *owner.DownloadResult:
		return json.Marshal(wire.ReleaseDeliveryStaged{Handle: r.Handle, DownloadId: r.ID})
	case *owner.RetainResult:
		return json.Marshal(wire.ReleaseDeliveryRetained{Record: r.Record})
	case *owner.PrepareResult:
		return json.Marshal(wire.ReleaseDeliveryRetained{Record: r.Record})
	case *owner.UnprepareResult:
		return json.Marshal(wire.ReleaseDeliveryRetained{Record: r.Record})
	case *owner.LaunchResult:
		return json.Marshal(wire.ReleaseDeliveryLaunched{Outcome: string(r.Outcome), Code: some(string(r.Code)), Reason: some(r.Reason), Record: some(r.Record)})
	case *owner.SettleResult:
		return json.Marshal(settledOf(r))
	case *sweep.NextResult:
		return json.Marshal(sweptOf(r))
	case *owner.VerifyResult, *owner.DiscardResult, *owner.ReclaimResult:
		return json.Marshal(wire.Empty{})
	}
	return nil, errResult
}

// stateOf is where the work is. A result that cannot be written has failed: what
// it left on disk is not known by its answer.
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
