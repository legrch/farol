package envelope

import "context"

// MethodConflictError names the first method that two merged sets both
// register. Merge never lets a later set replace an earlier handler.
type MethodConflictError struct {
	Name string
}

func (e *MethodConflictError) Error() string {
	return "desktop method registered twice: " + e.Name
}

// Merge unions method sets into a new map. A name that appears in more than one
// set (or twice in the same call) refuses the whole merge: a silently replaced
// handler is a lost desktop method. Nil sets are empty.
func Merge(sets ...map[string]Method) (map[string]Method, error) {
	merged := make(map[string]Method)
	for _, set := range sets {
		for name, method := range set {
			if _, exists := merged[name]; exists {
				return nil, &MethodConflictError{Name: name}
			}
			merged[name] = method
		}
	}
	return merged, nil
}

// When yields the methods only when enabled; otherwise nothing. The builder is
// not called for a disabled set, so it may dereference what only the enabled
// set guarantees.
func When(enabled bool, build func() map[string]Method) map[string]Method {
	if !enabled {
		return nil
	}
	return build()
}

// Guard returns a copy of the methods whose handlers refuse with unavailable()
// when admitted() is false before the call or after it returns. A handler's own
// result or error is passed through only while the guard still holds on both
// sides. Concurrent, AfterReply and every other field are kept as registered;
// the input map is not changed. A method with no handler stays without one, so
// registration validation still refuses it instead of finding it wrapped.
func Guard(methods map[string]Method, admitted func() bool, unavailable func() *Outcome) map[string]Method {
	guarded := make(map[string]Method, len(methods))
	for name, method := range methods {
		original := method.Handle
		if original == nil {
			guarded[name] = method
			continue
		}
		method.Handle = func(ctx context.Context, request Request) (*Outcome, error) {
			if !admitted() {
				return unavailable(), nil
			}
			result, err := original(ctx, request)
			if !admitted() {
				return unavailable(), nil
			}
			return result, err
		}
		guarded[name] = method
	}
	return guarded
}

// GuardWhen guards the methods only when enabled and otherwise leaves them as
// they are. admitted is never called for a disabled guard, so it may read what
// only the enabled case guarantees.
func GuardWhen(enabled bool, methods map[string]Method, admitted func() bool, unavailable func() *Outcome) map[string]Method {
	if !enabled {
		return methods
	}
	return Guard(methods, admitted, unavailable)
}
