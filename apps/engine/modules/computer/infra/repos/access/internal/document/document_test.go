package document

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
)

func TestFilePolicyPureLegacyMissingAndEmptyCompatible(t *testing.T) {
	b, s := filePolicyState(t, authority.LegacyProtectedFiles)
	for _, ownerEmpty := range []bool{false, true} {
		for _, taskEmpty := range []bool{false, true} {
			d := stateDocument(b, s)
			empty := authority.LegacyProtectedFiles
			if ownerEmpty {
				d.Approval.FilePolicy = &empty
			}
			if taskEmpty {
				for id, v := range d.Participants {
					v.Policy.FilePolicy = &empty
					d.Participants[id] = v
				}
			}
			raw, err := encodeDocument(d)
			if err != nil {
				t.Fatal(err)
			}
			restored, err := DecodeState(b, raw)
			if err != nil || restored.Approval.FilePolicy != authority.LegacyProtectedFiles || restored.Participants["main"].Value.Grant.FilePolicy != authority.LegacyProtectedFiles {
				t.Fatalf("legacy compatibility: %v", err)
			}
		}
	}
}
