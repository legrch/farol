package main

func execute(q request, p ports) response {
	if !validPID(q.PID) || (q.Action != "inspect" && q.Action != "signal") ||
		(q.Action == "signal" && (!validSignal(q.Signal) || !validToken(q.Token) || !validCommandScope(q))) {
		return response{
			Status: "error",
			Reason: "INVALID_REQUEST",
		}
	}
	if !p.supported {
		return response{
			Status: "unsupported",
			Reason: "UNSUPPORTED_OS",
		}
	}
	observed := p.inspect(q.PID)
	if q.Action == "inspect" {
		if q.Executable != "" && observed.Status == "present" {
			if observed.identity == nil || p.command == nil || !validCommandScope(q) {
				return response{
					Status: "unreadable",
					Reason: "IDENTITY_UNREADABLE",
				}
			}
			command := p.command(q)
			if command.Status != "present" {
				return command
			}
			observed.Executable, observed.AppPath, observed.ProfilePath = command.Executable, command.AppPath, command.ProfilePath
			if denied, ok := match(*observed.identity, p.inspect(q.PID)); !ok {
				return denied
			}
			observed.CommandVerified = true
		}
		return observed
	}
	if denied, ok := match(q.expected(), observed); !ok {
		return signalFailure(denied)
	}
	return p.signal(q)
}

// This second observation belongs at the native syscall boundary. It is NOT an
// atomic compare-and-signal: Darwin kill still addresses a numeric PID. Exit,
// PID reuse, exec or credential change between the final observations and kill remains
// possible. Two observations and precise start+boot tokens minimize that window;
// callers must not claim an identity-atomic syscall or a successful clean Quit.
// execute supplies the first lifetime observation; both phases correlate argv.
func checkedSignal(q request, inspect func(int) response, callerUID func() (uint32, bool), command func(request) response, kill func(int, string) response) response {
	if !validPID(q.PID) || !validSignal(q.Signal) || !validToken(q.Token) || !validCommandScope(q) {
		return response{
			Status: "error",
			Reason: "INVALID_REQUEST",
		}
	}
	uid, ok := callerUID()
	if !ok || uid != q.UID {
		return response{
			Status: "refused",
			Reason: "CALLER_UID_MISMATCH",
		}
	}
	if observed := command(q); observed.Status != "present" {
		return signalFailure(observed)
	}
	if denied, ok := match(q.expected(), inspect(q.PID)); !ok {
		return signalFailure(denied)
	}
	if observed := command(q); observed.Status != "present" {
		return signalFailure(observed)
	}
	return kill(q.PID, q.Signal)
}

// Signal's closed result vocabulary is sent/absent/refused/unknown. Failures
// before kill are refused (with the read classification retained in reason).
func signalFailure(r response) response {
	if r.Status == "absent" {
		return response{Status: "absent"}
	}
	if r.Reason == "" {
		r.Reason = "IDENTITY_UNREADABLE"
	}
	return response{
		Status: "refused",
		Reason: r.Reason,
	}
}
