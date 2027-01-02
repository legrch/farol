package ledger

import "testing"

func TestReadSettings(t *testing.T) {
	want := Edit{
		Workspace:  "work",
		Path:       "note.md",
		Generation: 3,
	}
	other := want
	other.Generation = 4
	for _, test := range []struct {
		name  string
		entry Entry
		read  SettingsRead
	}{
		{"connector scoped", Entry{Phase: Settled}, SettingsCrossed},
		{"another edit", Entry{
			Phase: Settled,
			Edit:  &other,
		}, SettingsCrossed},
		{"crossed and pending", Entry{
			Phase: Pending,
			Edit:  &other,
		}, SettingsCrossed},
		{"pending", Entry{
			Phase: Pending,
			Edit:  &want,
		}, SettingsPending},
		{"settled", Entry{
			Phase: Settled,
			Edit:  &want,
		}, SettingsReadable},
		{"unsettled", Entry{
			Phase: Unsettled,
			Edit:  &want,
		}, SettingsReadable},
	} {
		if got := ReadSettings(test.entry, want); got != test.read {
			t.Fatal(test.name, got)
		}
	}
}

func TestSettingsEditIsNilForConnectorRecords(t *testing.T) {
	if SettingsEdit(true, "work", "a.txt", 1) != nil {
		t.Fatal("connector record has a Settings edit identity")
	}
	if got := SettingsEdit(false, "work", "a.txt", 1); got == nil || *got != (Edit{
		Workspace:  "work",
		Path:       "a.txt",
		Generation: 1,
	}) {
		t.Fatal("Settings edit identity", got)
	}
}
