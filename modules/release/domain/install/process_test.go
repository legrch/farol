package install

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func unresolved(int) (string, error) {
	return "", errors.New("process executable resolver unavailable")
}

func TestClassifyRefusesOnlyProductionProcesses(t *testing.T) {
	for _, name := range []string{
		"/Applications/Farol.app/Contents/MacOS/Farol",
		"/Applications/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
		"/Users/runner/Library/Application Support/io.github.legrch.farol/installed-updates/op/launch-Farol.app/Contents/MacOS/Farol",
		"/Users/runner/Downloads/Farol.app/Contents/Resources/app/farol-backend",
		"/Users/runner/Downloads/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron",
		"/Users/runner/build/farol-backend",
		"farol-backend",
	} {
		if err := Classify("101 /usr/bin/login\n102 "+name+"\n", 42, unresolved); code(err) != "INSTALL_PRODUCTION_STILL_RUNNING" {
			t.Fatalf("production process admitted: %q: %v", name, err)
		}
	}
	for _, name := range []string{
		"/Applications/Farol Dev.app/Contents/MacOS/Farol Dev",
		"/Applications/Farol Dev.app/Contents/Resources/app/farol-backend",
		"/Applications/Farol Owner Preview.app/Contents/Resources/app/farol-backend",
		"/Applications/Another.app/Contents/Frameworks/Electron.app/Contents/MacOS/Electron",
	} {
		if err := Classify("101 /usr/bin/login\n102 "+name+"\n", 42, unresolved); err != nil {
			t.Fatalf("unrelated process refused: %q: %v", name, err)
		}
	}
	if err := Classify("101 /usr/bin/login\n42 /private/tmp/verified-target/farol-backend\n", 42, unresolved); err != nil {
		t.Fatalf("the adapter refused its own process: %v", err)
	}
	if err := Classify("42 farol-backend\n43 farol-backend\n", 42, unresolved); err == nil {
		t.Fatal("a second Farol backend was admitted")
	}
	if err := Classify("unparsed process inventory\n", 42, unresolved); code(err) != "INSTALL_PROCESS_OBSERVATION_UNKNOWN" {
		t.Fatalf("malformed process inventory: %v", err)
	}
}

func TestClassifyRefusalsAreExact(t *testing.T) {
	for _, tc := range []struct {
		name, output, want string
	}{
		{"empty", "", ""},
		{"blank lines and padding", "\n  101 /usr/bin/login  \n\n", ""},
		{"tab separator", "101\t/usr/bin/login\n", ""},
		{"production path", "101 /Applications/Farol.app/Contents/MacOS/Farol\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"case-folded path", "101 /Users/x/FAROL.APP/Contents/MacOS/x\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"installed execution", "101 /Users/x/Library/installed-execution/x\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"short primary title", "101 Farol\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"trailing slash backend", "101 /opt/farol-backend/\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"Dev backend", "101 /Applications/Farol Dev.app/Contents/Resources/app/farol-backend\n", ""},
		{"self even when production", "42 /Applications/Farol.app/Contents/MacOS/Farol\n", ""},
		{"production after malformed", "x /usr/bin/login\n101 Farol\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"malformed after production", "101 Farol\nx /usr/bin/login\n", "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"pid only", "101\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"zero pid", "0 /usr/bin/login\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"negative pid", "-1 /usr/bin/login\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
		{"unresolvable short Farol title", "101 farol-updater\n", "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := Classify(tc.output, 42, unresolved); code(err) != tc.want {
				t.Fatalf("error=%v, want %q", err, tc.want)
			}
		})
	}
}

func TestClassifyResolvesShortElectronTitles(t *testing.T) {
	for _, tc := range []struct {
		name       string
		title      string
		resolved   string
		resolveErr bool
		wantError  string
	}{
		{"production primary", "Electron", "/Applications/Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production snapshot", "Electron", "/Users/runner/Library/Application Support/io.github.legrch.farol/installed-updates/op/launch-Farol.app/Contents/Frameworks/Electron Runtime.app/Contents/MacOS/Electron", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production renderer helper", "Electron Helper (Renderer)", "/Applications/Farol.app/Contents/Frameworks/Electron Helper (Renderer).app/Contents/MacOS/Electron Helper (Renderer)", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"production GPU helper", "Farol Helper (GPU)", "/Applications/Farol.app/Contents/Frameworks/Farol Helper (GPU).app/Contents/MacOS/Farol Helper (GPU)", false, "INSTALL_PRODUCTION_STILL_RUNNING"},
		{"unrelated Electron", "Electron Helper", "/Applications/Another.app/Contents/MacOS/Electron Helper", false, ""},
		{"Dev short title", "Farol Dev", "/Applications/Farol Dev.app/Contents/MacOS/Farol Dev", false, ""},
		{"vanished PID", "Electron Helper (Renderer)", "", false, ""},
		{"live unreadable PID", "Electron Helper (Renderer)", "", true, "INSTALL_PROCESS_OBSERVATION_UNKNOWN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			err := Classify("42 /private/tmp/staged.app/farol-backend\n43 "+tc.title+"\n", 42, func(pid int) (string, error) {
				calls++
				if pid != 43 {
					t.Fatalf("resolved unexpected PID %d", pid)
				}
				if tc.resolveErr {
					return "", os.ErrPermission
				}
				return tc.resolved, nil
			})
			if calls != 1 || code(err) != tc.wantError {
				t.Fatalf("calls=%d error=%v, want %q", calls, err, tc.wantError)
			}
		})
	}
}

// base must stay filepath.Base for every name a process inventory can carry.
func TestBaseIsFilepathBase(t *testing.T) {
	for _, path := range []string{
		"", ".", "..", "/", "//", "///", "a", "a/", "a//", "/a", "/a/", "a/b", "a/b/", "a//b",
		"/a/b/c", "./a", "../a", "a/.", "a/..", " ", " /", "/ ", "a b/c d",
		"/Applications/Farol.app/Contents/MacOS/Farol", "/opt/farol-backend/", "farol-backend",
		"Electron Helper (Renderer)", "a\\b", "\\", "a/\\",
	} {
		if got, want := base(path), filepath.Base(path); got != want {
			t.Fatalf("base(%q) = %q, filepath.Base = %q", path, got, want)
		}
	}
}
