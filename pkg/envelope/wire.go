package envelope

import (
	"encoding/json"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
)

// ValidateValue reports whether value, once marshaled, matches the named closed
// wire shape. Marshaling comes first so the check sees exactly the bytes a peer
// would receive.
func ValidateValue(shape string, value any) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	return wire.Validate(shape, raw)
}

// Decimal renders v as the canonical base-10 string of the wire "decimal"
// kind, which carries 64-bit counters that a JSON number cannot hold exactly.
func Decimal(v uint64) string {
	return strconv.FormatUint(v, 10)
}
