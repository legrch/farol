package delivery

import (
	"context"
	"encoding/json"
	"errors"

	owner "github.com/legrch/farol/apps/engine/modules/release/app/services/delivery"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/sweep"
	"github.com/legrch/farol/apps/engine/modules/release/app/services/work"
	"github.com/legrch/farol/apps/engine/modules/release/domain/delivery"
	wire "github.com/legrch/farol/gen/desktop/v1"
	"github.com/legrch/farol/pkg/envelope"
	"github.com/legrch/farol/pkg/exchange"
)

var errResult = errors.New("release_delivery_result_unknown")

// wait answers where the work is, at the latest at the deadline of the request.
func (a *Adapter) wait(ctx context.Context, r envelope.Request) (*envelope.Outcome, error) {
	var body wire.ReleaseDeliveryWait
	if envelope.DecodeBody(r, "ReleaseDeliveryWait", &body) != nil {
		return envelope.InvalidRequest()
	}
	until, err := exchange.Deadline(envelope.Uint(body.DeadlineMillis))
	if err != nil {
		return envelope.InvalidRequest()
	}
	ctx, cancel := context.WithDeadline(ctx, until)
	defer cancel()
	at, err := a.works.Wait(ctx, work.WaitQuery{Work: body.Work})
	if err != nil {
		return refusal(err)
	}
	return answered(stateOf(at))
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
func stateOf(at *work.WaitResult) wire.ReleaseDeliveryState {
	failure := at.Failure
	var result json.RawMessage
	if at.State == work.Done {
		var err error
		if result, err = written(at.Result); err != nil {
			failure = delivery.Uncertain(delivery.StagingUnknown)
		}
	}
	out := wire.ReleaseDeliveryState{State: string(at.State), Stage: some(string(at.Stage)), Result: result}
	if at.Stage != "" {
		out.ReceivedBytes = decimal(at.Received)
	}
	if failure != nil {
		code := string(failure.Code)
		out.State, out.Code, out.Reason, out.Unknown = string(work.Failed), &code, some(failure.Reason), &failure.Unknown
		if failure.RetryAt > 0 {
			out.RetryAt = decimal(failure.RetryAt)
		}
	}
	return out
}
