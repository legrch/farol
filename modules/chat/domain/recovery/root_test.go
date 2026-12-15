package recovery

import "testing"

func TestRootNamespaces(t *testing.T) {
	for _, c := range []struct {
		root           string
		dev, installed bool
	}{
		{"/private/tmp/Farol Dev/farol-state/go-core", true, false},
		{"/private/tmp/Farol DEV/farol-state/go-core", true, false},
		{"/Farol Dev/farol-state/go-core", true, false},
		{"/Users/owner/Library/Application Support/io.github.legrch.farol/farol-state/go-core", false, true},
		{"/io.github.legrch.farol/farol-state/go-core", false, true},
		{"/private/tmp/Farol dev/farol-state/go-core", false, false},
		{"/private/tmp/Farol Dev copy/farol-state/go-core", false, false},
		{"/private/tmp/Farol/farol-state/go-core", false, false},
		{"/Users/owner/Library/Application Support/Farol/farol-state/go-core", false, false},
		{"/private/tmp/io.github.legrch.farol.dev/farol-state/go-core", false, false},
		{"/private/tmp/Farol Dev/go-core", false, false},
		{"/private/tmp/io.github.legrch.farol/go-core", false, false},
		{"/private/tmp/Farol Dev/farol-state/other", false, false},
		{"/private/tmp/Farol Dev/farol-state/go-core/chat", false, false},
		{"/farol-state/go-core", false, false},
		{"/go-core", false, false},
		{"/", false, false},
	} {
		if got := DevRoot(c.root); got != c.dev {
			t.Errorf("DevRoot(%q) = %v", c.root, got)
		}
		if got := InstalledRoot(c.root); got != c.installed {
			t.Errorf("InstalledRoot(%q) = %v", c.root, got)
		}
	}
}

// For the absolute clean paths callers admit, base and dir agree with
// filepath.Base and filepath.Dir; the expected values are written out.
func TestBaseAndDir(t *testing.T) {
	for _, c := range []struct{ path, base, dir string }{
		{"/", "/", "/"},
		{"/a", "a", "/"},
		{"/a/b", "b", "/a"},
		{"/a b/c d/e", "e", "/a b/c d"},
	} {
		if got := base(c.path); got != c.base {
			t.Errorf("base(%q) = %q, want %q", c.path, got, c.base)
		}
		if got := dir(c.path); got != c.dir {
			t.Errorf("dir(%q) = %q, want %q", c.path, got, c.dir)
		}
	}
}
