//go:build darwin || linux

package profile

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// scenario is one row of testdata/scenarios.json, which the desktop's reader of
// existing profiles answers too (tests/integration/core-profile-storage.test.ts).
type scenario struct {
	Name, Call, Computer, Refusal, Profile string
	Recorded                               *string
	Create, Mutations, Untouched           bool
	Gone                                   []string
	Setup                                  []struct{ Op, Path, Mode, Content, From string }
}

// stateDirectory is a new private state directory by its real path.
func stateDirectory(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(t.TempDir())
	if err == nil {
		err = os.Chmod(path, 0700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

// qualified is such a directory below a parent the profile policy accepts on
// every platform.
func qualified(t *testing.T) string {
	t.Helper()
	path, err := filepath.EvalSymlinks(profileBase(t))
	if err == nil {
		err = os.Chmod(path, 0700)
	}
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func check(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// tree is every entry below a directory with its mode and bytes.
func tree(t *testing.T, root string) []string {
	t.Helper()
	var entries []string
	check(t, filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		var content []byte
		if info.Mode().IsRegular() {
			if content, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		entries = append(entries, fmt.Sprintf("%s %s %q", strings.TrimPrefix(path, root), info.Mode(), content))
		return nil
	}))
	return entries
}

// arrange builds a scenario's state directory and answers the profile ID of an
// opening the setup made.
func arrange(t *testing.T, s scenario) (state, opened string) {
	t.Helper()
	state = stateDirectory(t)
	for _, step := range s.Setup {
		path := filepath.Join(state, step.Path)
		mode, _ := strconv.ParseUint(step.Mode, 8, 32)
		switch step.Op {
		case "open":
			first, err := Open(state, "computer")
			check(t, err)
			opened = first.Binding.ProfileID
		case "dir":
			check(t, os.Mkdir(path, os.FileMode(mode)))
		case "file":
			check(t, os.WriteFile(path, []byte(step.Content), os.FileMode(mode)))
			check(t, os.Chmod(path, os.FileMode(mode)))
		case "chmod":
			check(t, os.Chmod(path, os.FileMode(mode)))
		case "remove":
			check(t, os.RemoveAll(path))
		case "link":
			// To a private directory outside, or to a file there.
			outside := stateDirectory(t)
			if strings.HasSuffix(path, ".json") || strings.HasSuffix(path, ".lock") {
				outside = filepath.Join(outside, "target")
				check(t, os.WriteFile(outside, []byte(`{"computerId":"computer"}`), 0600))
			}
			check(t, os.Symlink(outside, path))
		case "hardlink":
			check(t, os.Link(filepath.Join(state, step.From), path))
		case "linked-state":
			link := filepath.Join(stateDirectory(t), "state")
			check(t, os.Symlink(state, link))
			state = link
		default:
			t.Fatal("unknown step", step.Op)
		}
	}
	return state, opened
}

func refusedAs(t *testing.T, err error, code Code) {
	t.Helper()
	var failure *Failure
	if !errors.As(err, &failure) || failure.Code != code || err.Error() != string(code) {
		t.Fatalf("refusal = %v, want %s", err, code)
	}
}

func TestOpenScenarios(t *testing.T) {
	raw, err := os.ReadFile("testdata/scenarios.json")
	check(t, err)
	var scenarios []scenario
	check(t, json.Unmarshal(raw, &scenarios))
	for _, s := range scenarios {
		t.Run(s.Name, func(t *testing.T) {
			state, same := arrange(t, s)
			real, err := filepath.EvalSymlinks(state)
			check(t, err)
			before := tree(t, real)
			if s.Call == "recorded" {
				if got := Recorded(state); got != *s.Recorded {
					t.Fatalf("recorded %q, want %q", got, *s.Recorded)
				}
			} else {
				open := Open
				if s.Call == "existing" {
					open = OpenExisting
				}
				got, err := open(state, s.Computer)
				if s.Refusal != "" {
					refusedAs(t, err, Code(s.Refusal))
					if after := tree(t, real); !slices.Equal(before, after) || got != (Opened{}) {
						t.Fatalf("the refused opening changed the state directory: %q, now %q", before, after)
					}
					return
				}
				check(t, err)
				want := s.Profile
				if want == "same" {
					want = same
				}
				if got.Create != s.Create || got.Mutations != s.Mutations || want != "new" && got.Binding.ProfileID != want || !ValidBinding(got.Binding) {
					t.Fatalf("opened %+v", got)
				}
				var stat unix.Stat_t
				check(t, unix.Lstat(got.Binding.Root, &stat))
				if got.Binding.Root != filepath.Join(state, "go-core") || got.Binding.Inode != stat.Ino || got.Binding.Device != uint64(stat.Dev) {
					t.Fatalf("binding %+v", got.Binding)
				}
				info, err := os.Lstat(filepath.Join(got.Binding.Root, "profile.json"))
				check(t, err)
				if s.Create && info.Mode() != 0600 {
					t.Fatal("marker", info.Mode())
				}
			}
			if s.Untouched {
				if after := tree(t, real); !slices.Equal(before, after) {
					t.Fatalf("the state directory changed: %q, now %q", before, after)
				}
			}
			for _, gone := range s.Gone {
				if _, err := os.Lstat(filepath.Join(state, gone)); !errors.Is(err, fs.ErrNotExist) {
					t.Fatal(gone, err)
				}
			}
		})
	}
}

// A first provisioning writes exactly one marker, as the desktop wrote it.
func TestOpenWritesTheMarker(t *testing.T) {
	state := stateDirectory(t)
	opened, err := Open(state, "computer")
	check(t, err)
	raw, err := os.ReadFile(filepath.Join(state, "go-core", "profile.json"))
	check(t, err)
	want := `{"schema":"farol-native-profile/2","profileId":"` + opened.Binding.ProfileID + `","computerId":"computer"}` + "\n"
	if string(raw) != want || len(opened.Binding.ProfileID) != 36 {
		t.Fatalf("marker %q", raw)
	}
}

// Another user's state directory is refused. Only the superuser can make one, so
// a directory that is the superuser's already stands in.
func TestOpenRefusesAnotherUsersStateDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("every directory is the superuser's")
	}
	_, err := Open("/", "computer")
	refusedAs(t, err, Storage)
}

func TestAdmitQualifiesTheChainAndHome(t *testing.T) {
	state, home := qualified(t), qualified(t)
	opened, err := Open(state, "computer")
	check(t, err)
	check(t, Admit(opened.Binding))
	check(t, AdmitHome(home))
	check(t, os.Chmod(home, 0755))
	check(t, AdmitHome(home))
	check(t, os.Chmod(home, 0775))
	refusedAs(t, AdmitHome(home), PathRefused)
	check(t, os.Chmod(home, 0700))
	link := filepath.Join(state, "home")
	check(t, os.Symlink(home, link))
	refusedAs(t, AdmitHome(link), PathRefused)
	refusedAs(t, AdmitHome(filepath.Join(home, "absent")), PathRefused)
	// An ancestor of the root that others may write could replace it.
	nested := filepath.Join(home, "shared", "state")
	check(t, os.MkdirAll(nested, 0700))
	opened, err = Open(nested, "computer")
	check(t, err)
	check(t, os.Chmod(filepath.Dir(nested), 0777))
	refusedAs(t, Admit(opened.Binding), PathRefused)
}
