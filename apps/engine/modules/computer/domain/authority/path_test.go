package authority

import "testing"

func TestRelativeCwd(t *testing.T) {
	for value, want := range map[string]bool{
		".": true, "src": true, "src/lib": true, "a b": true,
		"": false, "/src": false, "src/": false, "src//lib": false, "./src": false, "src/..": false, "..": false,
		"src\\lib": false, "src\x00": false, "src\n": false, "src\r": false, "src\t": false, "src\x01": false, "src\x7f": false,
	} {
		if got := RelativeCwd(value); got != want {
			t.Errorf("%q: got %v", value, got)
		}
	}
}
