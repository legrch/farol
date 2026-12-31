package operation

import (
	"context"

	chatread "github.com/legrch/farol/apps/engine/modules/chat/app/services/read"
	turnsvc "github.com/legrch/farol/apps/engine/modules/chat/app/services/turn"
)

// ConnectRead gives the read owner its turn command.
func ConnectRead(parts *chatread.Dependencies, sender *turnsvc.Service) {
	parts.Sender = turnSender{Sender: sender}
}

// turnSender is the one sender of queued turns as an operation asks it.
type turnSender struct{ Sender *turnsvc.Service }

func (s turnSender) Send(ctx context.Context, handle string) error {
	_, err := s.Sender.Send(ctx, turnsvc.SendCommand{Handle: handle})
	return err
}
