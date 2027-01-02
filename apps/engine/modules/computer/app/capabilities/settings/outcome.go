package settings

import (
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

// answer is the outcome of what run came to.
func (one *saving) answer(err error) Outcome {
	if err == nil {
		return one.saved()
	}
	return one.failure(err)
}

// saved is the answer of a write that is saved.
func (one *saving) saved() Outcome {
	s := one.s
	one.written = true
	if one.held != "" {
		// Said with every state from here on: only the next engine publishes.
		s.mu.Lock()
		s.holding = one.held
		s.mark()
		s.mu.Unlock()
	}
	switch one.held {
	case codeServed:
		return s.unknown(one.held)
	case codeHeld:
		return s.outcome(Done, one.held)
	}
	if one.publisher == nil {
		s.amend(one.ctx)
	}
	return s.done()
}

// failed refuses the write where nothing can have taken effect.
func (one *saving) failed(code string) Outcome {
	if one.attempted {
		return one.s.unknown(code)
	}
	return one.s.refused(code)
}

// failure is the answer of a write that failed with err.
func (one *saving) failure(err error) Outcome {
	s := one.s
	if s.lost() {
		s.lose()
		return one.failed(codeWriteFailed)
	}
	if !one.called {
		return one.failed(codeWriteFailed)
	}
	// The save may have landed before its readback failed: what the file holds
	// is the truth, and the document read before is only a fallback. After a
	// sent save it is only what is shown.
	reloaded, loadErr := s.deps.Documents.LoadDocument()
	if loadErr != nil {
		reloaded = nil
	}
	fallback := reloaded
	var moved sourceChanged
	if fallback == nil && errors.As(err, &moved) {
		fallback = moved.durable
	}
	unread, file := false, fallback
	if fallback == nil {
		// What was not sent left the file as it was.
		fallback, unread, file = one.before, one.sent, s.inFile()
	}
	if !s.reread(one.ctx, fallback, file, unread) {
		s.lose()
		return one.failed(codeWriteFailed)
	}
	// A credential settlement only: the fallback read returning exactly the
	// saved document is the proof the first readback would have given. A write
	// that withdrew authority keeps the stricter rule.
	if one.w.adopt && one.reading && one.publisher == nil && reloaded != nil && document.Same(reloaded, one.candidate) {
		if one.publish(reloaded) == nil && one.settle(reloaded) == nil {
			return one.saved()
		}
		if s.lost() {
			s.lose()
		}
		return one.failed(codeWriteFailed)
	}
	// A fence refusal wrote nothing, and names its reason.
	switch {
	case errors.Is(err, errIncomplete):
		return one.failed(codeIncomplete)
	case errors.Is(err, errLease):
		return one.failed(codeLeaseLost)
	}
	return one.failed(codeWriteFailed)
}
