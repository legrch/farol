package tunnel

import (
	"errors"
	"testing"
)

func TestOnlyWhatTheOwnerDeclinedIsARefusal(t *testing.T) {
	for status, err := range map[string]error{
		"refused":     refused("CODE"),
		"unavailable": unavailable("CODE"),
	} {
		if out, failed := refusal(err); failed != nil || out.Status != status || out.Code != "CODE" || err.Error() != status+": CODE" {
			t.Fatal(out, failed)
		}
	}
	lost := errors.New("lost")
	if out, err := refusal(lost); out != nil || !errors.Is(err, lost) {
		t.Fatal(out, err)
	}
}
