package install

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// retained is a completed retained update: receipt, journal and binding bytes.
type retained struct {
	saved, journal, binding []byte
	operation               Operation
}

func retainedFixture(t *testing.T) retained {
	t.Helper()
	operation := Operation{
		ID:     strings.Repeat("a", 32),
		Source: Build{Digest: strings.Repeat("b", 64), Version: "0.5.18", BuildID: strings.Repeat("c", 64)},
		Target: Build{Digest: strings.Repeat("d", 64), Version: "0.5.19", BuildID: strings.Repeat("e", 64)},
	}
	start := "Sun Nov  8 00:08:35 2026"
	saved := Saved{Schema: "farol.ready-update/1", Handle: "retained-update-handle", ObservedAt: "2026-11-08T00:08:35.000Z", Phase: "completed", RunningBuildID: operation.Target.BuildID, Operation: operation}
	saved.Manifest = SavedManifest{
		Schema: "farol.github-release/1", Repository: "legrch/farol", Channel: "stable", Product: "Farol",
		BundleID: "io.github.legrch.farol", Version: operation.Target.Version, BuildVersion: "75",
		SourceCommit: strings.Repeat("2", 40), SourceTreeDigest: strings.Repeat("3", 64),
		BuildID: operation.Target.BuildID, ArtifactSha256: operation.Target.Digest,
		ArchiveSha256: strings.Repeat("4", 64), ArchiveName: "Farol-0.5.19-darwin-arm64.zip",
		ArchiveSize: 1024, Platform: "darwin", Arch: "arm64", Signing: "unsigned",
	}
	saved.Helper = &Helper{PID: 2147483647, ProcessStart: &start}
	encode := func(value any) []byte {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	binding := fmt.Sprintf("{\"installLocation\":\"shared\",\"operationId\":\"%s\",\"schema\":\"farol.installed-operation-slot/1\",\"source\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"},\"target\":{\"buildId\":\"%s\",\"digest\":\"%s\",\"version\":\"%s\"}}\n",
		operation.ID, operation.Source.BuildID, operation.Source.Digest, operation.Source.Version,
		operation.Target.BuildID, operation.Target.Digest, operation.Target.Version)
	return retained{
		saved:     encode(saved),
		journal:   encode(Journal{Schema: "farol.installed-update-journal/1", Phase: "completed", OperationID: operation.ID, Source: operation.Source, Target: operation.Target}),
		binding:   []byte(binding),
		operation: operation,
	}
}

func candidate() Manifest {
	return Manifest{Version: "0.5.20", BuildVersion: "76", ArtifactSha256: strings.Repeat("f", 64), BuildID: strings.Repeat("1", 64)}
}

func mutate(t *testing.T, data []byte, change func(map[string]any)) []byte {
	t.Helper()
	var value map[string]any
	if err := json.Unmarshal(data, &value); err != nil {
		t.Fatal(err)
	}
	change(value)
	out, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestRetainedUpdateAdmission(t *testing.T) {
	r := retainedFixture(t)
	saved, ok := ParseSaved(r.saved, signature.Pin{})
	if !ok || saved.Helper.PID != 2147483647 || saved.Operation != r.operation {
		t.Fatalf("completed receipt refused: %+v", saved)
	}
	if !CandidateAdmitted(saved, candidate()) || !JournalAdmitted(r.journal, saved) || !BindingAdmitted(r.binding, saved) {
		t.Fatal("completed retained update refused")
	}
	same := Manifest{Version: r.operation.Target.Version, BuildVersion: "75", BuildID: r.operation.Target.BuildID, ArtifactSha256: r.operation.Target.Digest}
	if !CandidateAdmitted(saved, same) {
		t.Fatal("same verified build refused")
	}
	for _, changed := range []Manifest{
		{Version: "0.5.18", BuildVersion: "76"},
		{Version: "0.5.20", BuildVersion: "75"},
		{Version: "0.5.20", BuildVersion: "x"},
		{Version: "0.5", BuildVersion: "76"},
		{Version: r.operation.Target.Version, BuildVersion: "75", BuildID: candidate().BuildID, ArtifactSha256: r.operation.Target.Digest},
		{Version: r.operation.Target.Version, BuildVersion: "76", BuildID: r.operation.Target.BuildID, ArtifactSha256: r.operation.Target.Digest},
	} {
		if CandidateAdmitted(saved, changed) {
			t.Fatalf("incompatible build admitted: %+v", changed)
		}
	}
	upper := saved
	upper.Operation.ID = strings.Repeat("A", 32)
	if CandidateAdmitted(upper, candidate()) {
		t.Fatal("non-hex operation admitted")
	}
	if JournalAdmitted([]byte("{}"), saved) || BindingAdmitted(r.binding[:len(r.binding)-1], saved) || BindingAdmitted([]byte("{}"), saved) {
		t.Fatal("changed retained evidence admitted")
	}
}

func TestRetainedUpdateRejectsStartupIncompatibleRecords(t *testing.T) {
	r := retainedFixture(t)
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"missing handle", func(v map[string]any) { delete(v, "handle") }},
		{"missing observedAt", func(v map[string]any) { delete(v, "observedAt") }},
		{"manifest provenance", func(v map[string]any) { delete(v["manifest"].(map[string]any), "sourceCommit") }},
		{"manifest unknown field", func(v map[string]any) { v["manifest"].(map[string]any)["unexpected"] = true }},
		{"helper identity", func(v map[string]any) { delete(v["helper"].(map[string]any), "processStart") }},
		{"no helper", func(v map[string]any) { delete(v, "helper") }},
		{"helper pid", func(v map[string]any) { v["helper"].(map[string]any)["pid"] = 1 }},
		{"pending phase", func(v map[string]any) { v["phase"] = "pending" }},
		{"other schema", func(v map[string]any) { v["schema"] = "farol.ready-update/2" }},
		{"running build", func(v map[string]any) { v["runningBuildId"] = strings.Repeat("0", 64) }},
		{"download id", func(v map[string]any) { v["downloadId"] = "x" }},
		{"archive released", func(v map[string]any) { v["archiveReleased"] = "yes" }},
		{"long notes", func(v map[string]any) { v["notes"] = strings.Repeat("n", 4097) }},
		{"operation unknown field", func(v map[string]any) { v["operation"].(map[string]any)["unexpected"] = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if _, ok := ParseSaved(mutate(t, r.saved, tc.change), signature.Pin{}); ok {
				t.Fatal("startup-incompatible receipt admitted")
			}
		})
	}
	saved, _ := ParseSaved(r.saved, signature.Pin{})
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
	}{
		{"journal unknown field", func(v map[string]any) { v["unexpected"] = true }},
		{"operation build unknown field", func(v map[string]any) { v["source"].(map[string]any)["unexpected"] = true }},
		{"journal phase", func(v map[string]any) { v["phase"] = "pending" }},
		{"journal operation", func(v map[string]any) { v["operationId"] = strings.Repeat("b", 32) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if JournalAdmitted(mutate(t, r.journal, tc.change), saved) {
				t.Fatal("startup-incompatible journal admitted")
			}
		})
	}
}

func TestAdoptedBaseline(t *testing.T) {
	r := retainedFixture(t)
	var receipt map[string]any
	if err := json.Unmarshal(r.saved, &receipt); err != nil {
		t.Fatal(err)
	}
	profile := "/Users/owner/Library/Application Support/io.github.legrch.farol"
	adopted := map[string]any{
		"schema": "farol.adopted-baseline/1", "slot": "/Applications/Farol.app",
		"userData": profile, "adoptedAt": "2026-11-08T00:08:35.000Z",
		"manifest": receipt["manifest"],
	}
	encode := func() []byte {
		data, err := json.Marshal(adopted)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	if !AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("valid superseded adoption record refused")
	}
	if AdoptedBaseline(encode(), "/Users/other/profile", candidate()) {
		t.Fatal("adoption record of another profile admitted")
	}
	original := adopted["manifest"]
	newer := make(map[string]any)
	for key, value := range original.(map[string]any) {
		newer[key] = value
	}
	newer["version"], newer["buildVersion"], newer["archiveName"] = "0.5.21", "77", "Farol-0.5.21-darwin-arm64.zip"
	adopted["manifest"] = newer
	if AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("candidate older than adopted baseline admitted")
	}
	newer["version"], newer["buildVersion"], newer["archiveName"] = candidate().Version, candidate().BuildVersion, "Farol-"+candidate().Version+"-darwin-arm64.zip"
	if AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("different build at adopted baseline version admitted")
	}
	newer["buildId"], newer["artifactSha256"] = candidate().BuildID, candidate().ArtifactSha256
	if !AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("same build at adopted baseline version refused")
	}
	adopted["manifest"] = original
	adopted["adoptedAt"] = strings.Repeat("t", 65)
	if AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("long adoption time admitted")
	}
	adopted["adoptedAt"] = "changed"
	adopted["slot"] = "/tmp/foreign.app"
	if AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("foreign adoption record admitted")
	}
	adopted["slot"] = "/Applications/Farol.app"
	delete(adopted["manifest"].(map[string]any), "sourceCommit")
	if AdoptedBaseline(encode(), profile, candidate()) {
		t.Fatal("malformed adoption manifest admitted")
	}
}

func TestFingerprintMatchesTheStreamedDigest(t *testing.T) {
	items := [][]byte{[]byte("1:2:501:448"), nil, []byte("absent"), {0, 1}}
	streamed := sha256.New()
	for _, item := range items {
		streamed.Write([]byte{0})
		streamed.Write(item)
	}
	var want [32]byte
	copy(want[:], streamed.Sum(nil))
	if Fingerprint(items...) != want {
		t.Fatal("fingerprint differs from the streamed digest")
	}
	if Fingerprint([]byte("ab"), []byte("c")) == Fingerprint([]byte("a"), []byte("bc")) {
		t.Fatal("item boundaries are not bound")
	}
}

// The desktop counts a text in code points, so an emoji is one.
func TestRetainedTextLimitsAreTheDesktops(t *testing.T) {
	r := retainedFixture(t)
	set := func(key string) func(string) bool {
		return func(value string) bool {
			_, ok := ParseSaved(mutate(t, r.saved, func(v map[string]any) { v[key] = value }), signature.Pin{})
			return ok
		}
	}
	start := func(value string) bool {
		_, ok := ParseSaved(mutate(t, r.saved, func(v map[string]any) { v["helper"].(map[string]any)["processStart"] = value }), signature.Pin{})
		return ok
	}
	profile := "/Users/owner/profile"
	adopted := func(value string) bool {
		var receipt map[string]any
		if err := json.Unmarshal(r.saved, &receipt); err != nil {
			t.Fatal(err)
		}
		data, err := json.Marshal(map[string]any{"schema": "farol.adopted-baseline/1", "slot": Slot, "userData": profile, "adoptedAt": value, "manifest": receipt["manifest"]})
		if err != nil {
			t.Fatal(err)
		}
		return AdoptedBaseline(data, profile, candidate())
	}
	for _, c := range []struct {
		name  string
		admit func(string) bool
		limit int
		empty bool
	}{
		{"notes", set("notes"), 4096, true},
		{"handle", set("handle"), 4096, true},
		{"observedAt", set("observedAt"), 64, true},
		{"processStart", start, 128, false},
		{"adoptedAt", adopted, 64, true},
	} {
		if c.admit("") != c.empty {
			t.Errorf("%s: empty admitted = %t", c.name, !c.empty)
		}
		for _, full := range []string{strings.Repeat("a", c.limit), strings.Repeat("я", c.limit), strings.Repeat("😀", c.limit)} {
			if !c.admit(full) {
				t.Errorf("%s: %d code points in %d bytes refused", c.name, c.limit, len(full))
			}
			for _, more := range []string{"a", "я", "😀"} {
				if c.admit(full + more) {
					t.Errorf("%s: %d code points admitted", c.name, c.limit+1)
				}
			}
		}
	}
}

// releasedRecord is a record as v0.5.29 to v0.5.34 wrote it, from the corpus
// that the codec's tests read too.
func releasedRecord(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("../../../../../../tests/fixtures/update-released-records.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct{ Parts, Records map[string]json.RawMessage }
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	words := map[string]string{
		"<product>": "Farol", "<bundleId>": "io.github.legrch.farol", "<archiveName>": "Farol-0.5.35-darwin-arm64.zip",
		"<targetCommit>": strings.Repeat("1", 40), "<targetTree>": strings.Repeat("2", 64),
		"<targetBuildId>": strings.Repeat("3", 64), "<targetDigest>": strings.Repeat("4", 64),
		"<sourceBuildId>": strings.Repeat("5", 64), "<sourceDigest>": strings.Repeat("6", 64),
		"<archiveDigest>": strings.Repeat("7", 64), "<operationId>": strings.Repeat("8", 32),
		"<downloadId>": strings.Repeat("9", 32), "<handle>": "/fixture/archive.zip",
	}
	blank := regexp.MustCompile(`"<[A-Za-z]+>"`)
	var fill func([]byte) []byte
	fill = func(raw []byte) []byte {
		return blank.ReplaceAllFunc(raw, func(found []byte) []byte {
			key := string(found[1 : len(found)-1])
			if part, ok := corpus.Parts[key]; ok {
				return fill(part)
			}
			if words[key] == "" {
				t.Fatalf("nobody fills %s", key)
			}
			return []byte(`"` + words[key] + `"`)
		})
	}
	raw, ok := corpus.Records[name]
	if !ok {
		t.Fatalf("the corpus has no %q", name)
	}
	var line bytes.Buffer
	if err := json.Compact(&line, fill(raw)); err != nil {
		t.Fatal(err)
	}
	return append(line.Bytes(), '\n')
}

func TestReleasedRecordsAreAdmittedAndARepeatedKeyIsNot(t *testing.T) {
	receipt, journal := releasedRecord(t, "receipt, completed"), releasedRecord(t, "journal, completed")
	saved, ok := ParseSaved(receipt, signature.Pin{})
	if !ok {
		t.Fatal("a released receipt was refused")
	}
	// The helper before the Go one sorted its keys, as a map is written here.
	if !JournalAdmitted(journal, saved) || !JournalAdmitted(mutate(t, journal, func(map[string]any) {}), saved) {
		t.Fatal("a released journal was refused")
	}
	profile := "/Users/owner/profile"
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(receipt, &fields); err != nil {
		t.Fatal(err)
	}
	baseline := []byte(`{"schema":"farol.adopted-baseline/1","slot":"` + Slot + `","userData":"` + profile + `","manifest":` + string(fields["manifest"]) + `,"adoptedAt":""}`)
	newer := Manifest{Version: "0.5.36", BuildVersion: "91"}
	// The desktop refuses bytes that are not UTF-8. It takes half of a surrogate
	// pair, which Go would replace, so this reader refuses that too.
	for name, notes := range map[string]string{"not UTF-8": "\xff", "half of a pair": `\ud83d`, "the other half": `\ude00`} {
		if _, ok := ParseSaved(bytes.Replace(receipt, []byte("A clearer Setup."), []byte(notes), 1), signature.Pin{}); ok {
			t.Errorf("notes with %s admitted", name)
		}
	}
	firstKey := regexp.MustCompile(`\{"([A-Za-z])([A-Za-z0-9]*)":`)
	for _, record := range []struct {
		name    string
		data    []byte
		objects int
		admit   func([]byte) bool
	}{
		{"receipt", receipt, 6, func(b []byte) bool { _, ok := ParseSaved(b, signature.Pin{}); return ok }},
		{"journal", journal, 3, func(b []byte) bool { return JournalAdmitted(b, saved) }},
		{"baseline", baseline, 2, func(b []byte) bool { return AdoptedBaseline(b, profile, newer) }},
	} {
		if !record.admit(record.data) {
			t.Fatalf("%s refused before it was damaged", record.name)
		}
		text := string(record.data)
		objects := firstKey.FindAllStringSubmatchIndex(text, -1)
		if len(objects) != record.objects {
			t.Fatalf("%s has %d objects, want %d", record.name, len(objects), record.objects)
		}
		for _, at := range objects {
			first, rest := text[at[2]:at[3]], text[at[4]:at[5]]
			for _, key := range []string{first + rest, fmt.Sprintf(`\u%04x`, first[0]) + rest} {
				twice := text[:at[0]+1] + `"` + key + `":null,` + text[at[0]+1:]
				if record.admit([]byte(twice)) {
					t.Errorf("%s: %s twice at byte %d was admitted", record.name, key, at[0])
				}
			}
		}
	}
}
