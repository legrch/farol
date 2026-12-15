package recovery

import "testing"

func TestOperationID(t *testing.T) {
	for id, want := range map[string]bool{
		"0123abcd-4567-89ab-cdef-0123456789ab":  true,
		"00000000-0000-0000-0000-000000000000":  true,
		"0123ABCD-4567-89ab-cdef-0123456789ab":  false,
		"0123abcd4567-89ab-cdef-0123456789ab-":  false,
		"0123abcd-4567-89ab-cdef-0123456789a":   false,
		"0123abcd-4567-89ab-cdef-0123456789abc": false,
		"0123abcg-4567-89ab-cdef-0123456789ab":  false,
		"0123abcd-4567-89ab-cdef-0123456789a-":  false,
		"":                                      false,
	} {
		if got := OperationID(id); got != want {
			t.Errorf("OperationID(%q) = %v, want %v", id, got, want)
		}
	}
}
