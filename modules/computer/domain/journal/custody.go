package journal

// Custody is read-only custody of the transition journal, not a current grant
// or a caller ACK. A qualified logical certificate never claims delivery to the
// original UI.
type Custody struct {
	Journal    Journal
	Present    bool
	Restricted bool
	Delivery   string
}
