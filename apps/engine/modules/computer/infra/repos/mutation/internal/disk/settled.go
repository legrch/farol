package disk

// SettledSelection is an expected binding supplied by trusted composition.
// Neither selection nor observed journal metadata conveys authority.
type SettledSelection struct {
	OwnerID    string
	ProfileID  string
	ComputerID string
}

// RecordStep counts one decoded record. Steps run one at a time.
type RecordStep func() error
