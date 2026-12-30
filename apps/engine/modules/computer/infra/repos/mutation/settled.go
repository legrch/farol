package mutation

// SettledSelection is an expected binding supplied by trusted composition.
// Neither selection nor observed journal metadata conveys authority.
type SettledSelection struct {
	OwnerID, ProfileID, ComputerID string
}

type settledBytes struct {
	key string
	raw []byte
}
