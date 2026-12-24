package evidence

import "github.com/legrch/farol/apps/engine/modules/computer/domain/document"

// found is what a fault is found by: the system, the engine, the updater, the
// tunnel and their latest ends. A member the desktop knew nothing of is left
// out, so a report without them reads as it always has.
func (f Facts) found() []document.Pair {
	var out []document.Pair
	add := func(key string, value any) { out = append(out, document.Pair{Key: key, Value: value}) }
	if f.OSVersion != nil {
		add("system", object("osVersion", *f.OSVersion))
	}
	if f.EngineSHA256 != nil {
		add("engine", object("sha256", *f.EngineSHA256))
	}
	if u := f.Update; u != nil {
		add("update", object(present("phase", u.Phase, "code", u.Code, "blockedBy", u.BlockedBy, "version", u.Version)...))
	}
	if t := f.Tunnel; t != nil {
		add("tunnel", object(present("current", t.Current, "running", t.Running, "wasRunning", t.WasRunning,
			"unresolved", t.Unresolved, "exited", t.Exited, "exitCode", t.ExitCode, "signal", t.Signal)...))
	}
	if len(f.Ends) > 0 {
		ends := make([]any, len(f.Ends))
		for i, e := range f.Ends {
			ends[i] = object(present("at", e.At, "source", e.Source, "phase", e.Phase, "event", e.Event, "code", e.Code,
				"state", e.State, "exitCode", e.ExitCode, "signal", e.Signal, "forced", e.Forced)...)
		}
		add("ends", ends)
	}
	return out
}

// present is the names and values given in turn, without those nil points to.
func present(members ...any) []any {
	var out []any
	for i := 0; i+1 < len(members); i += 2 {
		value := members[i+1]
		switch v := value.(type) {
		case *string:
			if v == nil {
				continue
			}
			value = *v
		case *bool:
			if v == nil {
				continue
			}
			value = *v
		case *int32:
			if v == nil {
				continue
			}
			value = float64(*v)
		}
		out = append(out, members[i], value)
	}
	return out
}
