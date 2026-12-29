package start

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	connector "github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// open opens the session under a new runtime and challenge and prepares the
// lifecycle for its launch contract.
func (a *attempt) open(held connector.Settings, selected tunnel.Executable, reference string) Outcome {
	deps := a.s.deps
	runtimeID, challenge := deps.NewID(), deps.NewID()
	sum := sha256.Sum256([]byte(challenge))
	challengeSum := hex.EncodeToString(sum[:])
	a.effected = true
	if err := deps.Receipts.Clear(a.kept); err != nil {
		return a.end(connector.RefusedStart)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	digest, err := connector.Intent{
		BuildID: deps.BuildID, RuntimeID: runtimeID, ComputerGeneration: held.Computer.Generation,
		ConnectorGeneration: held.Connector.Generation, ChallengeSHA256: challengeSum,
	}.Digest()
	if err != nil {
		return a.end(connector.RefusedStart)
	}
	request := capability.OpenRequest{
		RequestID: deps.NewID(), OperationID: deps.NewID(), RuntimeID: runtimeID,
		ComputerGeneration: held.Computer.Generation, ConnectorGeneration: held.Connector.Generation,
		IntentDigest: digest, ChallengeSHA256: challengeSum, RecoveryFrom: a.from,
	}
	opened, err := deps.Session.Open(a.kept, request)
	// A session without its launch contract may be published.
	if err == nil && (opened.LaunchFile == "" || opened.LaunchSHA256 == "") {
		err = &connector.OpenError{Unknown: true}
	}
	if err != nil {
		return a.unopened(err, request)
	}
	if !a.permitted() {
		return a.withdrawn()
	}
	if err := deps.Lifecycle.Prepare(a.kept, opened.LaunchSHA256, a.seen); err != nil {
		// The Stop which withdrew this start outranks its preparation.
		if !a.permitted() {
			return a.withdrawn()
		}
		return a.end(connector.ClassifyStart(connector.StartFault{Stage: connector.StageOpen, Code: code(err)}).Refusal)
	}
	return a.tunnel(held, selected, reference, opened, challenge)
}

// unopened classifies the end of an open. An unknown one keeps its identities as
// the sticky runtime generation, and is never opened again.
func (a *attempt) unopened(err error, request capability.OpenRequest) Outcome {
	var failed *connector.OpenError
	if !errors.As(err, &failed) {
		failed = &connector.OpenError{Unknown: true}
	}
	outcome := connector.ClassifyStart(failed.Fault())
	if outcome.Runtime == connector.RuntimeUnknown {
		a.record(outcome.Runtime, connector.LostOpenGeneration(request.RequestID, request.OperationID),
			request.ComputerGeneration)
	}
	answer := a.end(outcome.Refusal)
	if failed.Unknown || failed.Classified {
		answer.Attempt = &Attempt{RequestID: request.RequestID, OperationID: request.OperationID, Unknown: failed.Unknown}
	}
	return answer
}
