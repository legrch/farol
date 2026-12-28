package connection

func classify(poll *ControlPlane) (State, Reason) {
	details := poll.Details
	category := ""
	if details.FailureCategory != nil {
		category = *details.FailureCategory
		if !failureCategory(category) {
			return StateUnobserved, reasonFailureUnobserved
		}
	}
	switch category {
	case "canceled":
		return StateChecking, reasonFailureCanceled
	case "request_error":
		return StateUnobserved, reasonRequestUnobserved
	}
	if details.HTTPStatus != nil {
		status := *details.HTTPStatus
		// A poll the server does not know is one of a tunnel that is gone, or
		// of a key that may not see it: no retry mends it.
		if status == 401 || status == 403 || status == 404 {
			return StateActionRequired, reasonAuthorizationRequired
		}
		if status == 429 || status >= 500 {
			return StateUnavailable, reasonHTTPUnavailable
		}
	}
	if category == "timeout" || category == "network_error" {
		return StateUnavailable, reasonTransportUnavailable
	}
	// Any other refusal of the server: Farol does not know its cause, and it
	// never reads as connected.
	if details.HTTPStatus != nil && *details.HTTPStatus >= 400 && *details.HTTPStatus < 500 {
		return StateUnavailable, reasonFailureUnobserved
	}
	return StateUnobserved, reasonFailureUnobserved
}

func failureCategory(value string) bool {
	switch value {
	case "http_error", "timeout", "canceled", "network_error", "request_error":
		return true
	}
	return false
}
