package update

// close stops network requests once and waits for every issued operation.
func (t *turn) close(ticket ticket) {
	t.closers = append(t.closers, ticket.call)
	if !t.closed {
		t.closed = true
		t.tell(Effect{Kind: CancelPending})
	}
}

// abandon records a write that may still land. Nothing can confirm it
// afterwards, so neither Close nor the hand-off does.
func (t *turn) abandon(code string) {
	if t.abandoned == "" {
		t.abandoned = code
	}
}

// drain answers Close when nothing is outstanding. A drained updater is not a
// confirmed one while an abandoned write may still land.
func (t *turn) drain() {
	if !t.closed || t.lane.busy || t.write.wait.ID != 0 || t.seen.wait.ID != 0 {
		return
	}
	if !t.closeDrained {
		t.closeDrained = true
		t.closeCode = t.abandoned
	}
	for _, call := range t.closers {
		t.complete(Completion{Call: call, Command: Close, Failed: t.closeCode != "", Code: t.closeCode})
	}
	t.closers = nil
}
