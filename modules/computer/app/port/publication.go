package port

// ApprovalStatus is the consumer-owned view of the access Store's protected
// approval state: its revision, the published generation and whether an
// approval is present. It is a plain value copied at the Store boundary.
type ApprovalStatus struct {
	Revision, Generation uint64
	ApprovalPresent      bool
}
