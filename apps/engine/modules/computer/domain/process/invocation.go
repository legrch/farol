// Package process holds the passive values of one process launch that carry
// behaviour.
package process

// Invocation is the exact consumer-selected CLI input. AdmissionID must match
// the selected lease's existing Grant.AuthorityID. Session/model are exact opaque
// provider correlation, not entitlement, permission or latest-session lookup.
type Invocation struct {
	RuntimeID, SessionID, ModelID, AdmissionID string
	Arguments                                  []string
	Input                                      []byte
}

func (v Invocation) Clone() Invocation {
	v.Arguments = append([]string(nil), v.Arguments...)
	v.Input = append([]byte(nil), v.Input...)
	return v
}
