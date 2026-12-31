package ledger

// Retire reports whether retirement must keep its outcome unknown: some
// record is pending or unsettled. It is judged once, after the ledger froze.
func Retire(entries Entries) bool {
	unknown := false
	entries(func(e Entry) bool {
		unknown = e.Missing || e.Phase != Settled
		return !unknown
	})
	return unknown
}
