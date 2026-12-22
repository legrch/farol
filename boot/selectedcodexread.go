package boot

import (
	"context"

	wire "github.com/legrch/farol/gen/desktop/v1"
	computerport "github.com/legrch/farol/modules/computer/app/port"
	"github.com/legrch/farol/modules/computer/app/services/publication"
	"github.com/legrch/farol/modules/computer/domain/authority"
	"github.com/legrch/farol/modules/task/app/port"
	"github.com/legrch/farol/modules/task/contracts/selectedthread"
	"github.com/legrch/farol/modules/task/desktop/delegation"
	taskpublication "github.com/legrch/farol/modules/task/desktop/publication"
	codexclient "github.com/legrch/farol/modules/task/infra/clients/codex"
	"github.com/legrch/farol/transport/desktop"
)

const selectedCodexReadMethod = "task.codex.selected.read"

// The two trusted launcher flags form one optional selection.
type codexReadLaunchFlag = delegation.LaunchFlag

func decodeCodexReadLaunch(host, temp codexReadLaunchFlag, native bool) (*delegation.ReadLaunch, error) {
	return delegation.DecodeReadLaunch(host, temp, native)
}

// Trusted composition only. It reuses one original Task reader and owns no
// Client, admission, journal or native qualification. Normal startup leaves nil.
type connectorCodexRead struct {
	hostID string
	reader selectedthread.Reader
}

type connectorCodexReadSeal struct {
	read      *delegation.SealedRead
	selection wire.TaskSelectedCodexReadSelection
}

func (s *computerConnector) codexReadSeal(slot *connectorSlot) *connectorCodexReadSeal {
	if s.codexRead == nil {
		return nil
	}
	read, err := delegation.SealRead(s.lifetime, s.codexRead.hostID, codexclient.SelectedPort(s.codexRead.reader), s.publishedCodexRead(slot))
	if err != nil {
		return nil
	}
	return &connectorCodexReadSeal{read: read, selection: read.Selection()}
}

// publishedCodexRead reads what the current publication names, under the
// connector owner's existing current-publication gate. The callback only copies
// values; it performs no IO or Task/Computer reentry.
func (s *computerConnector) publishedCodexRead(slot *connectorSlot) port.SelectedOwner {
	return func(ctx context.Context) (out port.SelectedPublication, err error) {
		err = slot.Attachment().owner.WithCurrent(ctx, func(binding *computerport.TaskBinding) error {
			p := selectionOf(s.root.held(publication.HeldQuery{State: true, Known: true}).Known)
			ref, err := taskpublication.Reference(p.read)
			if err != nil {
				return err
			}
			out, err = codexclient.PublishedRead(binding != nil, p.codex, ref)
			return err
		})
		return out, err
	}
}

// A single existing Computer read lease narrows each socket operation.
func (s *computerConnector) selectedCodexReadRoute(slot *connectorSlot, seal *connectorCodexReadSeal) desktop.Method {
	return seal.read.Method(func(ctx context.Context) (port.SelectedLease, error) {
		lease, err := slot.Attachment().route.admit(ctx, authority.Read)
		if err != nil {
			return port.SelectedLease{}, err
		}
		return port.SelectedLease{Deadline: lease.Deadline(), Current: func(ctx context.Context) error {
			return lease.WithSnapshot(ctx, lease.Binding().ParticipantID, func(computerport.AccessSnapshot) error { return nil })
		}}, nil
	})
}
