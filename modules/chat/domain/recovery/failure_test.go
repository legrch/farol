package recovery

import "testing"

func TestRefusalSpelling(t *testing.T) {
	if Refused.Error() != "CHAT_PRESERVED_RECOVERY_REFUSED" {
		t.Fatal(Refused)
	}
}
