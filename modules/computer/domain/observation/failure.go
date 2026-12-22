package observation

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

// Retry is fixed, not chosen by a caller or native error.
func (f *Failure) Retry() string { return "never" }
