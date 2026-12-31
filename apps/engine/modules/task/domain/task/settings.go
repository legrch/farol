package task

// SettingsNumber preserves an exact JSON number, without a floating point
// conversion. Decoders normalize equivalent decimal spellings deterministically.
type SettingsNumber string

// MarshalJSON keeps a number distinct from a string in canonical comparison
// bytes. encoding/json validates the returned numeric token before using it.
func (n SettingsNumber) MarshalJSON() ([]byte, error) {
	return []byte(n), nil
}
