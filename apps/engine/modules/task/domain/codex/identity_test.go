package codex

import "testing"

func TestAdmitRefusesWhatAnotherAccountMayHaveWritten(t *testing.T) {
	good := Facts{
		Regular:     true,
		Owner:       501,
		Effective:   501,
		Permissions: 0o755,
		Size:        1,
	}
	for name, tc := range map[string]struct {
		change func(*Facts)
		want   Refusal
	}{
		"own file":        {func(*Facts) {}, ""},
		"root's file":     {func(f *Facts) { f.Owner = 0 }, ""},
		"at the limit":    {func(f *Facts) { f.Size = MaximumBytes }, ""},
		"directory":       {func(f *Facts) { f.Regular = false }, NotRegular},
		"another owner":   {func(f *Facts) { f.Owner = 502 }, WrongOwner},
		"group writable":  {func(f *Facts) { f.Permissions = 0o775 }, Writable},
		"world writable":  {func(f *Facts) { f.Permissions = 0o757 }, Writable},
		"empty":           {func(f *Facts) { f.Size = 0 }, Oversize},
		"above the limit": {func(f *Facts) { f.Size = MaximumBytes + 1 }, Oversize},
	} {
		facts := good
		tc.change(&facts)
		if got := Admit(facts); got != tc.want {
			t.Errorf("%s: %q", name, got)
		}
	}
}
