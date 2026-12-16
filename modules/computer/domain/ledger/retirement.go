package ledger

// Retire reports whether retirement must keep its outcome unknown: a
// self-test attempt is still busy or unconfirmed, or some record is pending
// or unsettled. It is judged once, after the ledger froze.
func Retire(busy bool, entries Entries) bool {
	if busy {
		return true
	}
	unknown := false
	entries(func(e Entry) bool {
		unknown = e.Missing || e.Phase != Settled
		return !unknown
	})
	return unknown
}
