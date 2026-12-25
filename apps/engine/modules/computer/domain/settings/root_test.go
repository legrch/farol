package settings

import "testing"

func TestProtected(t *testing.T) {
	for root, want := range map[string]bool{
		"/home/owner/.ssh":              true,
		"/home/owner/.ssh/keys":         true,
		"//home///owner/.ssh/":          true,
		"/HOME/Owner/.Ssh":              true,
		"/home/owner":                   false,
		"/":                             false,
		"/home/owner/.docker":           false,
		"/home/owner/.ssh2":             false,
		"/home/other/.ssh":              false,
		"/work/home/owner/.ssh":         false,
		"/home/owner/Library":           false,
		"/home/owner/library/keychains": true,
	} {
		if got := Protected(root, "/home/owner"); got != want {
			t.Error(root, "protected", got)
		}
	}
}
