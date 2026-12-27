package input

import (
	"regexp"
	"unicode/utf8"

	"github.com/legrch/farol/pkg/profile"
)

// Desktop treats computer IDs as opaque identifiers and permits leading punctuation.
var computerIDPattern = regexp.MustCompile(`^[A-Za-z0-9._:/-]{1,120}$`)

// DecodeProfileBinding reads the computer ID for an independently selected profile.
func DecodeProfileBinding(raw []byte, profileID string) (computerID string, err error) {
	if len(raw) == 0 || len(raw) > 4096 || !profile.ValidID(profileID) || !utf8.Valid(raw) || !safeEscapes(raw) {
		return "", errInput
	}
	fields, ok := object(raw, []string{"schema", "profileId", "computerId"}, nil)
	var schema, recordedID string
	if !ok || !texts(fields, map[string]*string{"schema": &schema, "profileId": &recordedID, "computerId": &computerID}) ||
		(schema != "farol-native-profile/1" && schema != "farol-native-profile/2") ||
		recordedID != profileID || !computerIDPattern.MatchString(computerID) {
		return "", errInput
	}
	return computerID, nil
}
