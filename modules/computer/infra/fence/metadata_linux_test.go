package fence

import (
	"os"
	"path/filepath"
	"testing"
)

func TestMetadataChangesStayBelowAWritableTree(t *testing.T) {
	for name, script := range map[string]string{
		"mode":           "chmod 777 ../other/secret",
		"absolute":       "chmod 777 $PWD/../other/secret",
		"through a link": "chmod 777 link",
		"below a link":   "chmod 777 directory/secret",
		"times":          "touch -d @1000000000 ../other/secret",
		"descriptor":     "./probe chmod-read-only ../other/secret",
		"owner":          "chown $UID ../other/secret && chmod 777 ../other/secret",
	} {
		check := func(without ...string) (changed bool, exit int, stderr string) {
			f := fenced(t).withProbe(t)
			// Readable but not writable: Landlock lets the command open it.
			f.plan.Roots = append(f.plan.Roots, identified(t, f.other, Read))
			for link, target := range map[string]string{"link": "../other/secret", "directory": "../other"} {
				if err := os.Symlink(target, filepath.Join(f.work, link)); err != nil {
					t.Fatal(err)
				}
			}
			result, _, stderr := f.run(t, script, without...)
			complete(t, result)
			info, err := os.Stat(filepath.Join(f.other, "secret"))
			if err != nil {
				t.Fatal(err)
			}
			return info.Mode().Perm() != 0o644 || info.ModTime().Unix() == 1000000000, code(result), stderr
		}
		if changed, exit, stderr := check(); changed || exit == 0 {
			t.Errorf("%s: changed=%v exit=%d %q", name, changed, exit, stderr)
		}
		if changed, exit, stderr := check(noFilter); !changed || exit != 0 {
			t.Errorf("%s: the test would not notice: changed=%v exit=%d %q", name, changed, exit, stderr)
		}
	}
}

func TestMetadataChangesInsideFollowTheOrdinaryRules(t *testing.T) {
	f := fenced(t).withProbe(t)
	if err := os.MkdirAll(filepath.Join(f.work, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	put(t, filepath.Join(f.work, "a", "b", "file"), "x", 0o600)
	result, stdout, stderr := f.run(t, `set -e
cd a/b; chmod 640 ../../a/b/file; stat -c %a file; ln -s "$PWD/file" absolute; chmod 604 absolute; stat -c %a file
touch -d '2001-09-09 01:46:40.123456789 UTC' file; stat -c %.9Y file; touch -h -d @5 absolute; stat -c %Y absolute file
chmod 700 .; stat -c %a .; `+f.probe+` chmod-read-only file; stat -c %a file; chown $UID file
if chmod 600 missing 2>/dev/null; then exit 9; fi; touch file; test "$(stat -c %Y file)" -gt 1000000001`)
	complete(t, result)
	if want := "640\n604\n1000000000.123456789\n5\n1000000000\n700\nallowed\n777\n"; code(result) != 0 || stdout != want {
		t.Fatalf("%d %q %q", code(result), stdout, stderr)
	}
}
