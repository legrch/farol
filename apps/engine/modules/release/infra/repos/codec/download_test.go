package codec

import (
	"encoding/json"
	"os"
	"testing"
)

func TestCurrentAlphaCorpus(t *testing.T) {
	// Independent symbolic records only. No private profile, native process,
	// physical package, persisted intent or installed acceptance is exercised.
	var cases []struct {
		Name  string
		Kind  string
		Value json.RawMessage
		Valid bool
	}
	data, err := os.ReadFile("testdata/alpha.json")
	if err != nil || json.Unmarshal(data, &cases) != nil {
		t.Fatalf("invalid corpus: %v", err)
	}
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			var err error
			switch c.Kind {
			case "journal":
				_, err = DecodeJournal(c.Value, acceptedOperation())
			case "restore":
				var restore *Restore
				if restore, err = DecodeRestore(c.Value); err == nil && restore.Operation != acceptedOperation() {
					err = BindingMismatch
				}
			case "retained":
				_, err = DecodeRetained(c.Value)
			case "receipt":
				_, err = DecodeReceipt(c.Value)
			case "download":
				_, err = DecodeDownload(c.Value)
			case "rejected":
				_, err = DecodeRejectedTarget(c.Value, acceptedOperation())
			default:
				t.Fatalf("unknown fixture kind %s", c.Kind)
			}
			if (err == nil) != c.Valid {
				t.Fatalf("error=%v, expected valid=%v", err, c.Valid)
			}
		})
	}
}
