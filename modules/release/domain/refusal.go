package domain

// Refusal is an explicit classified refusal. Unclassified adapter errors remain
// uncertain at any boundary at which staging or dispatch may have occurred.
type Refusal struct {
	Code             string
	RecoveryRequired *bool
}

func (f *Refusal) Error() string { return f.Code }
