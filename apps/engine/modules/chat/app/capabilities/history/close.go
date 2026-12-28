package history

// Close revokes the authority for good. It is idempotent and nil-safe.
func (h *Capability) Close() {
	if h == nil || h.state == nil {
		return
	}
	a := h.state
	a.gate.Lock()
	a.closed = true
	a.gate.Unlock()
}
