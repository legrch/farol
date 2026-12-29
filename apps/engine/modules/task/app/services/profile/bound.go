package profile

// Bound reports that this desktop peer, owner and Chat registry still name one
// backend.
func Bound[P comparable](peer P, owner string, chat Registry[P], judges Judges[P]) bool {
	return judges.Peer(peer) == nil && judges.Owner(owner) && !judges.Missing(chat) && chat.Peer() == peer && chat.Owner() == owner
}

// Registry is the identity of the Chat registry a lifetime is joined to. P is the
// desktop peer as composition names it.
type Registry[P comparable] interface {
	Peer() P
	Owner() string
}

// Judges are composition's checks of an identity. Missing reports an absent
// registry, a typed nil included.
type Judges[P comparable] struct {
	Peer    func(P) error
	Owner   func(string) bool
	Missing func(any) bool
}
