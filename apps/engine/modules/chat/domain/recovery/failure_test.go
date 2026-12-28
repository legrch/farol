package recovery

import "testing"

func TestRefusalSpelling(t *testing.T) {
	for code, want := range map[Code]string{
		Refused:            "CHAT_PRESERVED_RECOVERY_REFUSED",
		EmptyRefused:       "CHAT_EMPTY_RECOVERY_REFUSED",
		InterruptedRefused: "CHAT_INTERRUPTED_RETIREMENT_REFUSED",
	} {
		if code.Error() != want {
			t.Error(code)
		}
	}
}
