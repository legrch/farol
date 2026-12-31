package exchange

// QuiescePolling is transport shutdown after the actual Chat owner retires.
// It wakes an idle reciprocal poll without closing the pipe needed for the
// retirement ACK. Outstanding effects must settle first; this supplies no
// provider cleanup or retirement proof and cannot be reversed.
func (b *Client) QuiescePolling() error {
	if b.queue.Quiesce() != nil {
		return errExchangeNotQuiescent
	}
	return nil
}
