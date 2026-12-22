package update

// close stops network requests once and waits for every issued operation.
func (t *turn) close(ticket ticket) {
	t.closers = append(t.closers, ticket.call)
	if !t.closed {
		t.closed = true
		t.tell(Effect{Kind: CancelPending})
	}
}

// drain answers Close when nothing is outstanding. A drained updater is not a
// confirmed one while an expired notice write may still land.
func (t *turn) drain() {
	if !t.closed || t.lane.busy || t.write.wait.ID != 0 || t.seen.wait.ID != 0 {
		return
	}
	if !t.closeDrained {
		t.closeDrained = true
		if t.noticeExpired {
			t.closeCode = noticeUnknown
		}
	}
	for _, call := range t.closers {
		t.complete(Completion{Call: call, Command: Close, Failed: t.closeCode != "", Code: t.closeCode})
	}
	t.closers = nil
}
