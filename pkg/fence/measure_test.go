package fence

import "testing"

func TestSystemCovers(t *testing.T) {
	s := System{Trees: []string{"/usr", "/lib"}}
	for path, want := range map[string]bool{
		"/usr":           true,
		"/usr/bin/git":   true,
		"/usr2":          false,
		"/lib/../home/x": false,
		"/lib/x":         true,
		"/":              false,
	} {
		if got := s.Covers(path); got != want {
			t.Error(path, got)
		}
	}
}

// What every command may read is public: none of it may hold a credential.
func TestSystemFilesAreTheNamedPublicOnes(t *testing.T) {
	if len(systemFiles) != 10 {
		t.Fatal("a new file outside the approved directories needs a review here", len(systemFiles))
	}
	for _, file := range systemFiles {
		if file.Write != (file.Path == "/dev/null") || !plainPath(file.Path) {
			t.Error(file)
		}
	}
}
