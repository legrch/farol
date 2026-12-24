package lease

type Failure struct{ Code string }

func (f *Failure) Error() string { return f.Code }

func (*Failure) Retry() string { return "never" }
