package install

import (
	"encoding/json"

	"github.com/legrch/farol/apps/engine/modules/release/domain/check"
)

// object decodes a JSON object with exactly the required keys and no key
// outside required and optional. The bytes are UTF-8 with paired surrogates, and
// no key is named twice at any depth. The installed startup consumer parses the
// same shapes; keep these checks aligned with SavedReceipt, Journal and
// parseRetainedGithubReleaseManifest.
func object(raw []byte, required, optional []string) (map[string]json.RawMessage, bool) {
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil || value == nil || !check.Readable(raw) || check.RepeatedKey(raw) {
		return nil, false
	}
	allowed := make(map[string]bool, len(required)+len(optional))
	for _, key := range required {
		allowed[key] = true
		if _, exists := value[key]; !exists {
			return nil, false
		}
	}
	for _, key := range optional {
		allowed[key] = true
	}
	for key := range value {
		if !allowed[key] {
			return nil, false
		}
	}
	return value, true
}

// text is the JSON string at key; any other JSON type is refused.
func text(value map[string]json.RawMessage, key string) (string, bool) {
	raw, exists := value[key]
	if !exists || len(raw) == 0 || raw[0] != '"' {
		return "", false
	}
	var result string
	if json.Unmarshal(raw, &result) != nil {
		return "", false
	}
	return result, true
}

// boolean is the JSON boolean at key; any other JSON type is refused.
func boolean(value map[string]json.RawMessage, key string) (bool, bool) {
	raw, exists := value[key]
	if !exists || len(raw) == 0 || (raw[0] != 't' && raw[0] != 'f') {
		return false, false
	}
	var result bool
	if json.Unmarshal(raw, &result) != nil {
		return false, false
	}
	return result, true
}

// HexString reports whether value is exactly width lower-case hex digits.
func HexString(value string, width int) bool {
	if len(value) != width {
		return false
	}
	for _, c := range value {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
