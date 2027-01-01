package unused

import (
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
)

type row struct {
	name, within, reason string
}

// admitted are the functions that stay without a production caller.
var admitted = []row{
	{"(*Account).Revoke", "apps/engine/modules/chat/inbound/peers/conversation",
		"The test of Computer's read of an account withdraws a grant of Chat through it; the contract has no other way."},
	{"(*Client).State", "apps/engine/modules/chat/infra/clients/exchange",
		"The tests of the exchange client and of the browser's rpc adapter read the queue of calls through it."},
	{"(*Attempt).CollectionDone", "apps/engine/modules/computer/app/capabilities/command",
		"Tests of the command, the process service and the computer root wait on it for the collection of a child to end."},
	{"(*Attempt).CollectionErr", "apps/engine/modules/computer/app/capabilities/command",
		"Tests of the process service and the computer root read how the collection ended."},
	{"(*Attempt).Publication", "apps/engine/modules/computer/app/capabilities/command",
		"Tests of the process service and the computer root read what the attempt published."},
	{"(*Attempt).Result", "apps/engine/modules/computer/app/capabilities/command",
		"Tests of the process service and the computer root read the stored result of the attempt."},
	{"(*Capability).Idle", "apps/engine/modules/computer/app/capabilities/resume",
		"Resume's tests wait through it until every queued run has ended."},
	{"(*Capability).Cut", "apps/engine/modules/computer/app/capabilities/settings",
		"Settings' tests drive the loss of an acknowledgement through it."},
	{"New", "apps/engine/modules/computer/infra/clients/filesystem",
		"Tests of publication and access make a client without a file policy, which a program never does."},
	{"Create", "apps/engine/modules/computer/infra/repos/access",
		"Tests of publication, the folder and the computer root provision a new store with it, while a program calls OpenMode."},
	{"(*HostRuntimePlan).digest", "apps/engine/modules/computer/infra/clients/process",
		"The host runtime's test proves with it that the frozen plan does not change; its folder is pinned until the next native qualification."},
	{"(*Prepared).Invocation", "apps/engine/modules/computer/infra/clients/process",
		"The process and watchdog tests read the invocation that a prepared launch seals; its folder is pinned until the next native qualification."},
	{"(*Preparer).Scope", "apps/engine/modules/computer/infra/clients/process",
		"Only the supervised preparer's Scope calls it, which has no caller itself; its folder is pinned until the next native qualification."},
	{"(*SupervisedPreparer).Scope", "apps/engine/modules/computer/infra/clients/process",
		"No program asks a preparer for its scope since the port lost the method; its folder is pinned until the next native qualification."},
	{"(*RootScopedPlatformQualification).InvocationSHA256", "apps/engine/modules/computer/infra/clients/process",
		"The platform test reads that a copied qualification has its digest; its folder is pinned until the next native qualification."},
	{"(*RootScopedPlatformSelection).WrappedCommand", "apps/engine/modules/computer/infra/clients/process",
		"The platform, host and confinement tests read the command that a selection wraps; its folder is pinned until the next native qualification."},
	{"(*SupervisedPreparer).RetainedHandle", "apps/engine/modules/computer/infra/clients/process",
		"The watchdog and Git tests read which start stays retained; its folder is pinned until the next native qualification."},
	{"measureLaunchFiles", "apps/engine/modules/computer/infra/clients/process",
		"The measuring tests give it a launch filesystem of their own; its folder is pinned until the next native qualification."},
	{"sameHostRuntime", "apps/engine/modules/computer/infra/clients/process",
		"The host runtime's test compares two snapshots with it; its folder is pinned until the next native qualification."},
	{"configure", "apps/engine/modules/computer/infra/clients/process",
		"Only the Darwin launch calls its counterpart, and a test holds this stub to refuse; its folder is pinned until the next native qualification."},
	{"exitDetails", "apps/engine/modules/computer/infra/clients/process",
		"Only the Darwin launch calls its counterpart, and a test holds this stub to invent nothing; its folder is pinned until the next native qualification."},
	{"measureLaunch", "apps/engine/modules/computer/infra/clients/process",
		"Only the Darwin launch calls its counterpart, and a test holds this stub to refuse; its folder is pinned until the next native qualification."},
	{"NativeBoundary", "apps/engine/modules/task/infra/clients/codex",
		"The codex client's tests take one native boundary by itself, while a program shares what was read through nativeBoundaries."},
}

func isAdmitted(function Function) bool {
	return slices.ContainsFunc(admitted, func(entry row) bool {
		return entry.name == function.Name && entry.within == function.Package
	})
}

// wrong are the functions that both platforms report, and those that one reports
// in a file that the other does not build.
func wrong(first, second result, of func(result) []Function) []Function {
	var found []Function
	for _, pair := range [][2]result{{first, second}, {second, first}} {
		reported := map[Function]bool{}
		for _, function := range of(pair[1]) {
			reported[function] = true
		}
		for _, function := range of(pair[0]) {
			if (reported[function] || !pair[1].files[function.File]) && !slices.Contains(found, function) {
				found = append(found, function)
			}
		}
	}
	return found
}

func TestEveryProductionFunctionHasAProductionCaller(t *testing.T) {
	platforms := []string{"darwin", "linux"}
	results := make([]result, len(platforms))
	failures := make([]error, len(platforms))
	var searches sync.WaitGroup
	for index, goos := range platforms {
		searches.Go(func() {
			results[index], failures[index] = search(
				filepath.Join("..", "..", ".."), goos, []string{"./apps/engine/cmd/..."}, isAdmitted)
		})
	}
	searches.Wait()
	for _, err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, function := range wrong(results[0], results[1], func(r result) []Function { return r.beside }) {
		t.Errorf("%s: %s of %s has no production caller: delete it, or read the fact in the test another way",
			function.File, function.Name, function.Package)
	}
	unreached := wrong(results[0], results[1], func(r result) []Function { return r.functions })
	for _, entry := range admitted {
		if !slices.ContainsFunc(unreached, func(function Function) bool {
			return entry.name == function.Name && entry.within == function.Package
		}) {
			t.Errorf("%s of %s is admitted, but it is gone or has a caller: remove the row", entry.name, entry.within)
		}
		if entry.reason == "" {
			t.Errorf("%s of %s is admitted without a reason", entry.name, entry.within)
		}
	}
}

func module(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	files["go.mod"] = "module example.test/m\n\ngo 1.27\n"
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestFind(t *testing.T) {
	dir := module(t, map[string]string{
		"main.go": `package main

import (
	"fmt"
	"net/http"
	"time"

	"example.test/m/gen"
	"example.test/m/lib"
)

type named struct{}

func (named) String() string { return "named" }

type inner struct{}

func (*inner) Promoted() {}

type outer struct{ *inner }

type promoter interface{ Promoted() }

func init() {}

func main() {
	var reader lib.Reader = &lib.File{}
	reader.Read()
	var promoted promoter = outer{}
	promoted.Promoted()
	fmt.Println(named{})
	box := lib.Box[int]{}
	box.Put(1)
	use[int](sink{})
	apply(passed)
	gen.Used()
	local()
	_ = http.NewResponseController(&wrapped{}).SetReadDeadline(time.Time{})
}

type wrapped struct{ http.ResponseWriter }

func (*wrapped) SetReadDeadline(time.Time) error { return nil }

func ping(n int) {
	if n > 0 {
		pong(n - 1)
	}
}

func pong(n int) { ping(n) }

func first() { second() }

func second() {}

type putter[T any] interface {
	Take(T)
	Close()
}

type sink struct{}

func (sink) Take(int) {}

func (sink) Close() {}

// alone shares one name with putter and lacks the other, so it is no putter.
type alone struct{}

func (alone) Close() {}

func use[T any](to putter[T]) {}

func local() {
	type closer struct{ lib.File }
	var reader lib.Reader = &closer{}
	reader.Read()
}

func apply(call func()) { call() }

func passed() {}
`,
		"lib/lib.go": `package lib

type Reader interface{ Read() }

type File struct{}

func (*File) Read() {}

func (File) Forgotten() {}

type Box[T any] struct{ value T }

func (b *Box[T]) Put(value T) { b.value = value }

func (b *Box[T]) String() string { return "box" }

func (b *Box[T]) Dropped() {}

func Nobody() {}

func Tested() {}

func Itself(n int) {
	if n > 0 {
		Itself(n - 1)
	}
}

type Failure struct{}

func (Failure) Error() string { return "failure" }

func (Failure) Unwrap() error { return nil }
`,
		"lib/lib_test.go": `package lib

import "testing"

func TestTested(t *testing.T) { Tested() }
`,
		"gen/gen.go": `package gen

func Used() {}

func Unused() {}
`,
	})
	found, err := Find(dir, "linux", "./...")
	if err != nil {
		t.Fatal(err)
	}
	want := []Function{
		{Name: "alone.Close", Package: "", File: "main.go"},
		{Name: "first", Package: "", File: "main.go"},
		{Name: "ping", Package: "", File: "main.go"},
		{Name: "pong", Package: "", File: "main.go"},
		{Name: "second", Package: "", File: "main.go"},
		{Name: "(*Box).Dropped", Package: "lib", File: "lib/lib.go"},
		{Name: "File.Forgotten", Package: "lib", File: "lib/lib.go"},
		{Name: "Itself", Package: "lib", File: "lib/lib.go"},
		{Name: "Nobody", Package: "lib", File: "lib/lib.go"},
		{Name: "Tested", Package: "lib", File: "lib/lib.go"},
	}
	if !slices.Equal(found, want) {
		t.Errorf("found %v, want %v", found, want)
	}
}

func TestWhatAKeptFunctionCallsIsReachedAndItselfIsNot(t *testing.T) {
	dir := module(t, map[string]string{
		"main.go": "package main\n\nfunc main() {}\n\nfunc kept() { helper() }\n\nfunc helper() {}\n\nfunc dead() {}\n",
	})
	found, err := search(dir, "linux", []string{"."}, func(f Function) bool { return f.Name == "kept" })
	if err != nil {
		t.Fatal(err)
	}
	if len(found.functions) != 3 || len(found.beside) != 1 || found.beside[0].Name != "dead" {
		t.Errorf("all %v, beside the kept %v", found.functions, found.beside)
	}
}

func TestFindFailsOnAPackageWithAnError(t *testing.T) {
	dir := module(t, map[string]string{"main.go": "package main\n\nfunc main() { missing() }\n"})
	if _, err := Find(dir, "linux", "./..."); err == nil {
		t.Error("a package that does not compile was searched")
	}
}

func TestWrongNeedsBothPlatformsWhenBothBuildTheFile(t *testing.T) {
	dir := module(t, map[string]string{
		"main.go":   "package main\n\nfunc main() { here() }\n\nfunc neither() {}\n\nfunc linuxCalls() {}\n",
		"darwin.go": "//go:build darwin\n\npackage main\n\nfunc here() {}\n\nfunc onlyDarwin() {}\n",
		"linux.go":  "//go:build linux\n\npackage main\n\nfunc here() { linuxCalls() }\n",
	})
	var results []result
	for _, goos := range []string{"darwin", "linux"} {
		found, err := search(dir, goos, []string{"."}, nil)
		if err != nil {
			t.Fatal(err)
		}
		results = append(results, found)
	}
	var names []string
	for _, function := range wrong(results[0], results[1], func(r result) []Function { return r.functions }) {
		names = append(names, function.Name)
	}
	if want := []string{"neither", "onlyDarwin"}; !slices.Equal(names, want) {
		t.Errorf("wrong %v, want %v", names, want)
	}
}
