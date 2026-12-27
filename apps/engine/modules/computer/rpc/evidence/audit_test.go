package evidence

import "testing"

// A log that cannot be read is the report's to say.
func TestAnUnavailableLogIsAnError(t *testing.T) {
	read, err := Log{}.Retained(t.Context(), writer, nil)
	if err == nil || read.Entries != nil {
		t.Fatal(read, err)
	}
}
