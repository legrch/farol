package intent

import (
	"context"
	"errors"
	"strconv"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	peerport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/peer"
	workspacepeer "github.com/legrch/farol/apps/engine/modules/computer/inbound/peers/workspace"
)

// excludedCode is told of a file under a path that the owner excluded.
const excludedCode = "WORKSPACE_PATH_EXCLUDED"

// errCrossed: the file that came back is not the one that was asked for.
var errCrossed = errors.New("crossed_computer_result")

// Read asks for the whole file. The receipt's counters were minted by the
// admission as decimals.
func (p *Client) Read(ctx context.Context, receipt peerport.ReadReceipt, folder, path string) (peerport.ReadFile, error) {
	call, err := p.newID()
	if err != nil {
		return peerport.ReadFile{}, err
	}
	epoch, _ := strconv.ParseUint(receipt.TaskEpoch, 10, 64)
	generation, _ := strconv.ParseUint(receipt.Generation, 10, 64)
	request := workspacepeer.ReadRequest{
		OwnerID:       receipt.OwnerID,
		SessionID:     receipt.SessionID,
		TaskID:        receipt.TaskID,
		TaskEpoch:     epoch,
		ParticipantID: receipt.ParticipantID,
		TurnID:        receipt.TurnID,
		Generation:    generation,
		CallID:        call,
		WorkspaceID:   folder,
		RelativePath:  path,
	}
	out, err := p.read(ctx, request)
	if err != nil {
		var refused *workspacepeer.Failure
		if errors.As(err, &refused) && refused.Retry == "never" {
			if refused.Excluded {
				return peerport.ReadFile{}, failure.Wrap(failure.Refused, excludedCode, err)
			}
			return peerport.ReadFile{}, failure.Wrap(failure.Refused, refused.Code, err)
		}
		return peerport.ReadFile{}, err
	}
	// A file of another call is never disclosed.
	if out == nil || out.TaskID != request.TaskID || out.TurnID != request.TurnID || out.CallID != call || out.WorkspaceID != folder || out.RelativePath != path {
		return peerport.ReadFile{}, errCrossed
	}
	return peerport.ReadFile{
		Text:  out.Text,
		Bytes: out.Bytes,
	}, nil
}
