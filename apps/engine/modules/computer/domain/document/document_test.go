package document

import (
	"errors"
	"os"
	"strings"
	"testing"
)

const firstComputer = "00000000-0000-4000-8000-000000000001"

func TestDefaultIsTheFirstRunDocument(t *testing.T) {
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	file := string(File(first))
	if !strings.HasPrefix(file, "{\n  \"schema\": 1,\n  \"revision\": 1,\n  \"general\"") || !strings.HasSuffix(file, "}\n") {
		t.Fatal(file)
	}
	again, err := Read([]byte(file))
	if err != nil || string(File(again)) != file {
		t.Fatal(err)
	}
	if first.Text("computer.computerId") != firstComputer || first.Text("setup.computer.needsAction") != "Add a read-only workspace." {
		t.Fatal(file)
	}
}

// The desktop's tests take their first document from this file, which only this
// test writes: a run with FAROL_WRITE_FIXTURES=1 records it.
func TestTheDesktopsFirstDocumentIsTheDefault(t *testing.T) {
	const path = "../../../../../../tests/fixtures/settings-first-run.json"
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	if os.Getenv("FAROL_WRITE_FIXTURES") == "1" {
		if err := os.WriteFile(path, File(first), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	held, err := os.ReadFile(path)
	if err != nil || string(held) != string(File(first)) {
		t.Fatalf("%s is not the first document of the engine: %v", path, err)
	}
}

func TestReadFillsSectionsAnOlderBuildLacked(t *testing.T) {
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	older := first.Without("nativeHosts").Without("connectors").Without("setup.journey").
		Without("computer.commands").Without("computer.pendingEdit")
	read, err := Parse(older)
	if err != nil {
		t.Fatal(err)
	}
	if read.Text("computer.commands") != "none" || read.Count("computer.commandGeneration") != 0 || read.Count("nativeHosts.generation") != 1 ||
		read.Text("setup.journey.currentStep") != "chatgpt" || read.Get("computer.pendingEdit") != nil ||
		read.Text("connectors.secureMcp.profile") != "farol" {
		t.Fatalf("%s", Compact(read))
	}
}

func TestReadRefusesAnotherShape(t *testing.T) {
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	for name, other := range map[string]*Object{
		"newer schema":       first.With("schema", uint64(2)),
		"unknown key":        first.With("extra", true),
		"nested unknown":     first.With("setup.connect.extra", true),
		"no revision":        first.Without("revision"),
		"null commands":      first.With("computer.commands", nil),
		"negative consent":   first.With("computer.commandGeneration", -1.0),
		"fractional consent": first.With("computer.commandGeneration", 0.1),
		"missing step":       first.Without("setup.verify"),
	} {
		if _, err := Parse(other); !errors.Is(err, ErrShape) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := Read([]byte("{")); !errors.Is(err, ErrSyntax) {
		t.Fatal(err)
	}
	if _, err := Default("not-an-id"); !errors.Is(err, ErrShape) {
		t.Fatal(err)
	}
}

func TestFolderRules(t *testing.T) {
	folder := New(Pair{"workspaceId", firstComputer}, Pair{"root", "/a/b"}, Pair{"label", " b "},
		Pair{"access", "read"}, Pair{"excludedPaths", []any{"/a/b/c"}})
	out, _, ok := workspace(folder, true)
	if !ok || out.(*Object).Text("label") != "b" {
		t.Fatal("a folder with an exclusion below it")
	}
	for name, other := range map[string]*Object{
		"the root itself":   folder.With("excludedPaths", []any{"/a/b"}),
		"outside":           folder.With("excludedPaths", []any{"/a/bc"}),
		"twice":             folder.With("excludedPaths", []any{"/a/b/c", "/a/b/c"}),
		"parent component":  folder.With("root", "/a/b/.."),
		"trailing slash":    folder.With("root", "/a/b/"),
		"relative":          folder.With("root", "a/b"),
		"another's journal": folder.With("continuity", New()),
	} {
		if _, _, ok := workspace(other, true); ok {
			t.Error(name)
		}
	}
}

func TestTimesAndJournalPaths(t *testing.T) {
	for value, want := range map[string]bool{
		"2026-10-04T09:00:00.000Z": true, "2028-02-29T23:59:59.999Z": true, "+010000-01-01T00:00:00.000Z": true,
		"2026-02-29T00:00:00.000Z": false, "2026-02-30T00:00:00.000Z": false, "2026-10-04T24:00:00.000Z": false,
		"2026-10-04T09:00:00Z": false, "+002026-10-04T09:00:00.000Z": false, "-000000-01-01T00:00:00.000Z": false,
	} {
		if CanonicalTime(value) != want {
			t.Error(value)
		}
	}
	for value, want := range map[string]bool{
		"a/b.md": true, "": false, "/a": false, "a/": false, `a\b`: false, "a//b": false, "../a": false, "a\tb": false,
		strings.Repeat("a", 4096): true, strings.Repeat("a", 4097): false,
	} {
		if relative(value) != want {
			t.Errorf("%q", value)
		}
	}
}

// Evidence reads Task source evidence as a saved document holds it.
func Evidence(value any) (*Object, error) {
	out, _, ok := taskEvidence(value, true)
	if !ok {
		return nil, ErrShape
	}
	return out.(*Object), nil
}

func TestEvidenceAgreesWithItself(t *testing.T) {
	digest := func(c string) string { return strings.Repeat(c, 64) }
	side := func(status string, more ...Pair) *Object {
		return New(append([]Pair{{"status", status}, {"executablePath", "/x/codex"},
			{"executableSha256", digest("a")}, {"baseSchemaSha256", digest("b")}}, more...)...)
	}
	handoff := side("supported", Pair{"contract", New(Pair{"projectBoundCreateStatus", true},
		Pair{"schemaSha256", digest("d")}, Pair{"version", "1.2.3"}, Pair{"protocol", "codex-app-server/v2"})})
	absent := side("unavailable", Pair{"code", "CODEX_HOST_FOLLOWUP_UNAVAILABLE"})
	out, err := Evidence(New(Pair{"followup", absent}, Pair{"handoff", handoff}))
	if err != nil {
		t.Fatal(err)
	}
	if got := out.At("handoff").Keys(); got[0] != "executablePath" || got[3] != "status" {
		t.Fatal(got)
	}
	changed := side("unavailable", Pair{"code", "CODEX_HOST_TASK_SOURCE_CHANGED"})
	for name, evidence := range map[string]*Object{
		"one side changed": New(Pair{"handoff", changed}, Pair{"followup", absent}),
		"another host":     New(Pair{"handoff", handoff}, Pair{"followup", absent.With("executablePath", "/y")}),
		"base contract":    New(Pair{"handoff", handoff.With("contract.schemaSha256", digest("b"))}, Pair{"followup", absent}),
	} {
		if _, err := Evidence(evidence); !errors.Is(err, ErrShape) {
			t.Error(name)
		}
	}
}

// A JavaScript Date holds 8.64e15 milliseconds either side of 1970, and the
// desktop calls a document with a time outside them corrupt.
func TestTimesStayWithinAJavaScriptDate(t *testing.T) {
	for value, want := range map[string]bool{
		"+275760-09-13T00:00:00.000Z": true, "+275760-09-13T00:00:00.001Z": false,
		"-271821-04-20T00:00:00.000Z": true, "-271821-04-19T23:59:59.999Z": false,
		"+999999-01-01T00:00:00.000Z": false, "-999999-01-01T00:00:00.000Z": false,
	} {
		if CanonicalTime(value) != want {
			t.Error(value, !want)
		}
	}
}

func TestSavedCommandBytes(t *testing.T) {
	first, err := Default(firstComputer)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{"none", "verification", "workspace", "full"} {
		want := strings.Replace(string(File(first)), `"commands": "none"`, `"commands": "`+value+`"`, 1)
		saved, err := Read([]byte(want))
		if err != nil || saved.Text("computer.commands") != value || string(File(saved)) != want {
			t.Fatal(value, err)
		}
	}
}
