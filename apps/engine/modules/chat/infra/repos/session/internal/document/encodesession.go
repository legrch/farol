package document

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/session"
)

const (
	sessionKind           = "context_session"
	SessionCode           = "CONTEXT_STATE"
	stateIdentityMismatch = Code("CONTEXT_STATE_IDENTITY_MISMATCH")
)

// EncodeSession refuses a session its record schema would not read back.
func EncodeSession(s session.Session) ([]byte, error) {
	read, ok := session.Read(s.Value())
	if !ok {
		return nil, Code(SessionCode + "_INVALID")
	}
	return body(SessionCode, sessionKind, "session", read.Value())
}

// DecodeSession accepts the session of the same context, whatever provider
// selection it names now.
func DecodeSession(value any, binding session.Binding) (session.Session, error) {
	s, ok := stored(value)
	if !ok {
		return session.Session{}, fault(value, SessionCode)
	}
	if !s.Binding().SameSession(binding) {
		return session.Session{}, stateIdentityMismatch
	}
	return s, nil
}

func stored(value any) (session.Session, bool) {
	f, ok := wrapped(value, sessionKind, "session")
	if !ok {
		return session.Session{}, false
	}
	return session.Read(f["session"])
}

// DecodeTaskBinding lists the task directory named key by its session record.
func DecodeTaskBinding(value any, key string) session.TaskBinding {
	s, ok := stored(value)
	if !ok || BindingKey(s.Binding()) != key {
		return session.TaskBinding{Key: key}
	}
	return session.TaskBinding{
		Readable: true,
		Binding:  s.Binding(),
	}
}
