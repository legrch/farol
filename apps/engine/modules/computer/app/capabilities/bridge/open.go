package bridge

import (
	"context"
	"errors"
	"strconv"

	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/connector"
)

// Open asks the session once. What the session says published nothing is
// refused as if it was never sent; every other failure of an asked open is
// unknown, whatever class it carries, since a slot may be left behind it.
func (s *Capability) Open(ctx context.Context, in capabilityport.StartSessionOpenParams) (capabilityport.Opened, error) {
	s.State.Lock()
	if s.pending || s.blocked || s.current != nil {
		s.State.Unlock()
		return capabilityport.Opened{}, unsent(codeBusy)
	}
	s.pending = true
	s.State.Unlock()
	defer func() {
		s.State.Lock()
		defer s.State.Unlock()
		s.pending = false
	}()

	request, err := s.request(ctx, in)
	if err != nil {
		return capabilityport.Opened{}, err
	}
	bounded, cancel := s.Deadlines.WithTimeout(ctx, openBound)
	defer cancel()
	opened, err := s.Sessions.Open(bounded, request)

	s.State.Lock()
	defer s.State.Unlock()
	var unpublished *domain.UnpublishedError
	switch {
	case errors.As(err, &unpublished):
		var classified interface {
			Code() string
		}
		if errors.As(unpublished, &classified) {
			return capabilityport.Opened{}, unsent(classified.Code())
		}
		return capabilityport.Opened{}, unsent(codeRefused)
	case err != nil:
		s.blocked = true
		return capabilityport.Opened{}, &domain.OpenError{
			Code:    "connector_open_unconfirmed",
			Unknown: true,
		}
	case opened.LaunchFile == nil || opened.LaunchSHA256 == nil:
		s.blocked = true
		return capabilityport.Opened{}, &domain.OpenError{
			Code:    "connector_launch_unconfirmed",
			Unknown: true,
		}
	}
	s.current = &opened.Endpoint.Binding
	return capabilityport.Opened{
		LaunchFile:   *opened.LaunchFile,
		LaunchSHA256: *opened.LaunchSHA256,
	}, nil
}

// request is the open as the session takes it, or the refusal that sends
// nothing. An open that is sent consumes the last closure, which a recovery
// needs settled, unused and exactly its own.
func (s *Capability) request(ctx context.Context, in capabilityport.StartSessionOpenParams) (connector.OpenCommand, error) {
	none := connector.OpenCommand{}
	publishing, cancel := s.Deadlines.WithTimeout(ctx, publishBound)
	defer cancel()
	current, err := s.Publication.Acknowledged(publishing, in.ComputerGeneration)
	if err != nil {
		var classified interface {
			Code() string
		}
		if errors.As(err, &classified) {
			return none, unsent(classified.Code())
		}
		return none, unsent(err.Error())
	}
	root := s.LifecycleRoot
	out := connector.OpenCommand{
		OperationID:         in.OperationID,
		Publication:         current,
		RuntimeID:           in.RuntimeID,
		ConnectorGeneration: strconv.FormatUint(in.ConnectorGeneration, 10),
		LaunchDigest:        in.IntentDigest,
		LifecycleRoot:       &root,
		RecoveryFrom:        in.RecoveryFrom,
	}
	// The session takes its request's shape as given.
	if !out.Shaped() {
		return none, unsent(codeInvalidOpen)
	}
	s.State.Lock()
	defer s.State.Unlock()
	if out.RecoveryFrom != nil && (s.consumed || s.closure == nil || s.closure.Recovery != "settled" ||
		s.closure.Binding != *out.RecoveryFrom) {
		return none, unsent(codeRecovery)
	}
	if s.closure != nil {
		s.consumed = true
	}
	return out, nil
}
