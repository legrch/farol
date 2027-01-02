package envelope

// InvalidRequest is the closed refusal of a malformed desktop request. It
// happens before any effect and is never retryable with the same body.
func InvalidRequest() (*Outcome, error) {
	return &Outcome{
		Status: "refused",
		Code:   "invalid_ingress_request",
	}, nil
}
