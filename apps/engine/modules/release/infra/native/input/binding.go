package input

import (
	"regexp"
	"unicode/utf8"

	"github.com/legrch/farol/pkg/profile"
)

// Desktop treats computer IDs as opaque identifiers and permits leading punctuation.
var computerIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,120}$`)

// DecodeProfileBinding reads the two identities of the profile marker.
func DecodeProfileBinding(raw []byte) (profileID, computerID string, err error) {
	if len(raw) == 0 || len(raw) > 4096 || !utf8.Valid(raw) || !safeEscapes(raw) {
		return "", "", errInput
	}
	fields, ok := object(raw, []string{"schema", "profileId", "computerId"}, nil)
	var schema string
	if !ok || !texts(fields, map[string]*string{"schema": &schema, "profileId": &profileID, "computerId": &computerID}) ||
		(schema != "farol-native-profile/1" && schema != "farol-native-profile/2") ||
		!profile.ValidID(profileID) || !computerIDPattern.MatchString(computerID) {
		return "", "", errInput
	}
	return profileID, computerID, nil
}
