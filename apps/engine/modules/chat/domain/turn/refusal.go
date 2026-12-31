package turn

// Refusal is a start that is known to have admitted nothing. Every other error of
// a start leaves that unknown.
type Refusal struct {
	Code string
	Err  error
}

func (r *Refusal) Error() string { return r.Code }

func (r *Refusal) Unwrap() error { return r.Err }
