package browser

type Reply interface{ browserReply() }

type PreparedReply struct {
	Saved     bool
	Readiness string
	Binding   Binding
	Code      string
}
type VerifiedReply struct{ Verification Verification }
type SentReply struct {
	Binding                      Binding
	VerificationID, Status, Code string
}

// The adapter bounds Events before allocation and copies them to the application
// port. Root must not mutate a reply concurrently with returning it.
type ObservedReply struct {
	Events []Observation
	Gap    bool
}
type CancelledReply struct {
	Binding      Binding
	Status, Code string
}
type DisposedReply struct {
	Lease     Lease
	Confirmed bool
	Code      string
}

func (PreparedReply) browserReply()  {}
func (VerifiedReply) browserReply()  {}
func (SentReply) browserReply()      {}
func (ObservedReply) browserReply()  {}
func (CancelledReply) browserReply() {}
func (DisposedReply) browserReply()  {}
