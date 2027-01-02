package conversation

import (
	"strings"
	"testing"
	"time"
)

const (
	action = "7d9a9a52-5d7c-4d6b-9d1e-0c9c5a0f4a11"
	saved  = "https://chatgpt.com/c/12345678-abcd-4abc-8abc-123456789012"
)

var at = time.Date(2026, 11, 24, 12, 0, 0, 123456789, time.FixedZone("east", 2*3600))

func TestNewRecord(t *testing.T) {
	address := " \ufeff" + saved + "\t\n"
	record, ok := NewRecord(action, &address, at)
	want := Record{
		State:       RecordRetained,
		OperationID: action,
		Address:     saved,
		UpdatedAt:   "2026-11-24T10:00:00.123Z",
	}
	if !ok || record != want {
		t.Fatalf("%+v %v", record, ok)
	}
	record, ok = NewRecord(action, nil, at)
	want.State, want.Address = RecordUnresolved, ""
	if !ok || record != want {
		t.Fatalf("%+v %v", record, ok)
	}
	bad := "not a url"
	for name, attempt := range map[string]func() (Record, bool){
		"address":   func() (Record, bool) { return NewRecord(action, &bad, at) },
		"operation": func() (Record, bool) { return NewRecord("7d9a9a52", nil, at) },
		"year":      func() (Record, bool) { return NewRecord(action, nil, at.AddDate(8000, 0, 0)) },
	} {
		if record, ok := attempt(); ok || record != (Record{}) {
			t.Errorf("%s built %+v", name, record)
		}
	}
}

func TestRecordValid(t *testing.T) {
	record := Record{
		State:       RecordRetained,
		OperationID: action,
		Address:     saved,
		UpdatedAt:   "2026-11-24T10:00:00.123Z",
	}
	if !record.Valid() {
		t.Fatal("a whole record is refused")
	}
	for name, change := range map[string]func(*Record){
		"state":                 func(r *Record) { r.State = "cleared" },
		"operation":             func(r *Record) { r.OperationID = strings.ToUpper(action) },
		"time without millis":   func(r *Record) { r.UpdatedAt = "2026-11-24T10:00:00Z" },
		"time with a comma":     func(r *Record) { r.UpdatedAt = "2026-11-24T10:00:00,123Z" },
		"day":                   func(r *Record) { r.UpdatedAt = "2026-02-30T10:00:00.000Z" },
		"retained, no address":  func(r *Record) { r.Address = "" },
		"address not as kept":   func(r *Record) { r.Address = saved + " " },
		"unresolved with one":   func(r *Record) { r.State = RecordUnresolved },
		"address over the size": func(r *Record) { r.Address = "a:" + strings.Repeat("b", 2047) },
	} {
		changed := record
		change(&changed)
		if changed.Valid() {
			t.Errorf("%s is accepted: %+v", name, changed)
		}
	}
}

// The length is counted as JavaScript counts it, and a web address needs a host.
func TestAddress(t *testing.T) {
	for _, tc := range []struct {
		text string
		ok   bool
	}{
		{"a:" + strings.Repeat("b", 2046), true},
		{"a:" + strings.Repeat("b", 2047), false},
		{"a:" + strings.Repeat("🌊", 1023), true},
		{"a:" + strings.Repeat("🌊", 1023) + "bb", false},
		{"https://chatgpt.com/", true},
		{"HTTPS:chatgpt.com", true},
		{"https://", false},
		{"http:", false},
		{"https:///?x", false},
		{"/c/12345678", false},
		{"not a url", false},
		{"", false},
	} {
		if _, ok := Address(tc.text); ok != tc.ok {
			t.Errorf("Address(%.40q) = %v", tc.text, ok)
		}
	}
	if kept, ok := Address("\u0085https://x"); ok {
		t.Errorf("U+0085 is not a blank to trim: %q", kept)
	}
}
