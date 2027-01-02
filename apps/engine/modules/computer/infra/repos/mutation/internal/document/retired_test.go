package document

import (
	"strconv"
	"strings"
	"testing"
)

// Each kind names its identity in one place. The same identity in another place,
// or in two, is no record that Farol wrote, whatever its key says.
func TestARetiredIdentityStandsInItsOwnPlace(t *testing.T) {
	const identity = `{"scope":"owner-settings","operationId":"00000000-0000-4000-8000-000000000099","ownerId":"owner","profileId":"profile","computerId":"computer"}`
	shapes := map[int]string{
		ownIdentity:            `"identity":` + identity,
		creationIdentity:       `"creationIdentity":` + identity,
		creationRecordIdentity: `"creation":{"record":{"identity":` + identity + `}}`,
	}
	for version, known := range retiredKinds {
		line := func(places ...int) []byte {
			var body []string
			for _, place := range places {
				body = append(body, shapes[place])
			}
			return []byte(`{"schemaVersion":` + strconv.Itoa(int(version)) + `,"kind":"` + known.kind + `","record":{` + strings.Join(body, ",") + "}}\n")
		}
		if _, _, _, err := DecodeRetired(line(known.place)); err != nil {
			t.Fatal(version, "its own place", err)
		}
		for place := range shapes {
			if place == known.place {
				continue
			}
			for name, raw := range map[string][]byte{
				"misplaced":     line(place),
				"in two places": line(known.place, place),
			} {
				_, _, _, err := DecodeRetired(raw)
				if err == nil || err.Error() != "WORKSPACE_MUTATION_STATE_CORRUPT" {
					t.Error(version, place, name, err)
				}
			}
		}
	}
}
