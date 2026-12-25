package codec

import (
	"bytes"
	"encoding/json"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestBoundsEncodingAndPrivateErrors(t *testing.T) {
	for _, data := range [][]byte{
		[]byte(`{"private fixture":"value"}`),
		[]byte(`{"schema":true}`),
		[]byte(`null`),
		[]byte(`[]`),
		[]byte(`{} {}`),
		[]byte(`{"v":"\ud800"}`),
		[]byte(`{"v":"\udc00"}`),
		[]byte(`{"v":"\ud800\u0041"}`),
		[]byte{'{', '"', 'x', '"', ':', '"', 0xff, '"', '}'},
	} {
		_, err := DecodeRetained(data)
		if err == nil || (err != Invalid && err != EncodingInvalid) || strings.Contains(err.Error(), "private") {
			t.Fatalf("invalid/private boundary leaked: %v", err)
		}
	}
	if _, err := DecodeRetained(bytes.Repeat([]byte{' '}, MaxRecordBytes+1)); err != Oversized {
		t.Fatalf("unchecked record bound: %v", err)
	}
	op := acceptedOperation()
	j := Journal{Schema: "farol.installed-update-journal/1", Operation: op, Phase: "prepared"}
	data, _ := EncodeJournal(j)
	data = append(data, bytes.Repeat([]byte{' '}, MaxRecordBytes-len(data))...)
	if _, err := DecodeJournal(data, op); err != nil {
		t.Fatalf("exact read bound refused: %v", err)
	}
	j.Source.Version = strings.Repeat("a", MaxHelperRecordBytes)
	if _, err := EncodeJournal(j); err != Oversized {
		t.Fatalf("helper writer bound missed: %v", err)
	}
	// Preserve valid paired Unicode exactly, including a literal escaped backslash.
	if m, err := decode([]byte(`{"v":"\ud83d\ude00","literal":"\\ud800"}`)); err != nil || m["v"] != "😀" || m["literal"] != `\ud800` {
		t.Fatalf("valid Unicode changed: %v, %v", m, err)
	}
	if _, ok := text(strings.Repeat("😀", 64), 0, 128); !ok {
		t.Fatal("UTF-16 max boundary refused")
	}
	if _, ok := text(strings.Repeat("😀", 65), 0, 128); ok {
		t.Fatal("TS persisted string bound widened")
	}
}

type releasedRecord struct {
	name string
	data []byte
	// read is the reader that Go has for this record.
	read func([]byte) (any, error)
}

func reader[T any](decode func([]byte) (*T, error)) func([]byte) (any, error) {
	return func(data []byte) (any, error) {
		value, err := decode(data)
		if value == nil {
			return nil, err
		}
		return value, err
	}
}

func boundReader[T any](decode func([]byte, Operation) (*T, error)) func([]byte) (any, error) {
	return reader(func(data []byte) (*T, error) { return decode(data, acceptedOperation()) })
}

// releasedRecords are the records of v0.5.29 to v0.5.34 that Go can read, with
// the fixture's blanks filled in. The same file is given to the desktop's code
// by tests/integration/installed-update-released-records.test.ts.
func releasedRecords(t *testing.T) []releasedRecord {
	t.Helper()
	data, err := os.ReadFile("../../../../../../../tests/fixtures/update-released-records.json")
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Parts   map[string]json.RawMessage
		Records map[string]json.RawMessage
	}
	if err := json.Unmarshal(data, &corpus); err != nil {
		t.Fatal(err)
	}
	op := acceptedOperation()
	words := map[string]string{
		"<product>": "Farol", "<bundleId>": "fixture", "<archiveName>": "fixture.zip",
		"<targetCommit>": strings.Repeat("1", 40), "<targetTree>": strings.Repeat("2", 64),
		"<targetBuildId>": op.Target.BuildID, "<targetDigest>": op.Target.Digest,
		"<sourceBuildId>": op.Source.BuildID, "<sourceDigest>": op.Source.Digest,
		"<archiveDigest>": strings.Repeat("3", 64), "<operationId>": op.ID, "<downloadId>": strings.Repeat("4", 32),
		"<operationRoot>": "/fixture/operation", "<handle>": "/fixture/archive.zip",
		"<dev>": "16777233", "<ino>": "123456789012345678901234567890", "<birthtimeNs>": "1764500000000000000",
	}
	blank := regexp.MustCompile(`"<[A-Za-z]+>"`)
	var fill func([]byte) []byte
	fill = func(raw []byte) []byte {
		return blank.ReplaceAllFunc(raw, func(found []byte) []byte {
			key := string(found[1 : len(found)-1])
			if part, ok := corpus.Parts[key]; ok {
				return fill(part)
			}
			word, ok := words[key]
			if !ok {
				t.Fatalf("the fixture has a blank nobody fills: %s", key)
			}
			return []byte(`"` + word + `"`)
		})
	}
	readers := []struct {
		prefix string
		read   func([]byte) (any, error)
	}{
		{"ready", reader(DecodeRetained)},
		{"receipt", reader(DecodeReceipt)},
		{"download", reader(DecodeDownload)},
		{"restore", boundReader(DecodeRestore)},
		{"journal", boundReader(DecodeJournal)},
		// Only the desktop reads these.
		{"cleanup", nil}, {"skipped", nil}, {"postponed", nil}, {"seen", nil}, {"automatic", nil}, {"install on Quit", nil},
	}
	var found []releasedRecord
next:
	for name, raw := range corpus.Records {
		for _, r := range readers {
			if strings.HasPrefix(name, r.prefix) {
				if r.read != nil {
					var line bytes.Buffer
					// The versions of the shared operation differ from the fixture's.
					raw = fill(raw)
					raw = bytes.ReplaceAll(raw, []byte(`"0.5.34"`), []byte(`"`+op.Source.Version+`"`))
					raw = bytes.ReplaceAll(raw, []byte(`"0.5.35"`), []byte(`"`+op.Target.Version+`"`))
					if err := json.Compact(&line, raw); err != nil {
						t.Fatal(err)
					}
					line.WriteByte('\n')
					found = append(found, releasedRecord{name, line.Bytes(), r.read})
				}
				continue next
			}
		}
		t.Errorf("nobody said who reads %q", name)
	}
	if len(found) != 20 {
		t.Fatalf("%d records have a Go reader, want 20", len(found))
	}
	return found
}

func TestReleasedRecordsAreRead(t *testing.T) {
	for _, r := range releasedRecords(t) {
		t.Run(r.name, func(t *testing.T) {
			value, err := r.read(r.data)
			if err != nil {
				t.Fatal(err)
			}
			var kept *Retained
			switch v := value.(type) {
			case *Retained:
				kept = v
			case *Receipt:
				kept = &v.Retained
			default:
				return
			}
			var written struct {
				Notes  *string
				Helper json.RawMessage
			}
			if err := json.Unmarshal(r.data, &written); err != nil {
				t.Fatal(err)
			}
			if (kept.Notes == nil) != (written.Notes == nil) || kept.Notes != nil && *kept.Notes != *written.Notes {
				t.Fatal("notes changed on the way")
			}
			// "No helper is named" and "the helper refused" are two facts.
			if kept.HelperPresent != (written.Helper != nil) {
				t.Fatal("an absent helper reads like a null one")
			}
		})
	}
}

func TestDamagedReleasedRecordsAreRefused(t *testing.T) {
	damages := map[string]func(string) string{
		"empty":                  func(string) string { return "" },
		"one byte":               func(s string) string { return s[:1] },
		"half":                   func(s string) string { return s[:len(s)/2] },
		"without its last brace": func(s string) string { return s[:len(s)-2] },
		"null":                   func(string) string { return "null\n" },
		"a later schema":         func(s string) string { return strings.Replace(s, `/1"`, `/9"`, 1) },
		"an unknown field":       func(s string) string { return strings.Replace(s, "{", `{"later":1,`, 1) },
		"a byte-order mark":      func(s string) string { return "\ufeff" + s },
	}
	for _, r := range releasedRecords(t) {
		for name, damage := range damages {
			if value, err := r.read([]byte(damage(string(r.data)))); value != nil || err != Invalid {
				t.Errorf("%s, %s: %v, %v", r.name, name, value, err)
			}
		}
	}
}

// Every object of every record, at every depth, gets its first key twice. The
// real value stays last, which is the one Go's decoder would keep.
func TestRepeatedKeyIsRefusedAtEveryDepth(t *testing.T) {
	firstKey := regexp.MustCompile(`\{"([A-Za-z]+)":`)
	for _, r := range releasedRecords(t) {
		text := string(r.data)
		objects := firstKey.FindAllStringSubmatchIndex(text, -1)
		if len(objects) == 0 {
			t.Fatalf("%s has no object", r.name)
		}
		for _, at := range objects {
			key := text[at[2]:at[3]]
			escaped := `\u00` + string("0123456789abcdef"[key[0]>>4]) + string("0123456789abcdef"[key[0]&15]) + key[1:]
			for _, spelling := range []string{key, escaped} {
				twice := text[:at[0]+1] + `"` + spelling + `":null,` + text[at[0]+1:]
				if value, err := r.read([]byte(twice)); value != nil || err != Invalid {
					t.Errorf("%s: %q twice at byte %d: %v, %v", r.name, spelling, at[0], value, err)
				}
			}
		}
	}
	for text, want := range map[string]bool{
		`{"a":[{"b":1},{"b":2}],"b":{"a":1}}`:    false,
		`{"a":"a","b":["b","b","a"],"c":"a"}`:    false,
		`{"a":{},"b":[],"c":[[{}]],"d":{"d":1}}`: false,
		`{"a":[[{"b":1,"b":1}]]}`:                true,
		`{"a":{"b":{}},"a":1}`:                   true,
		`{"a":[],"b":1,"a":[]}`:                  true,
		`{"":1,"":2}`:                            true,
	} {
		if got := repeatedKey([]byte(text)); got != want {
			t.Errorf("%s: repeated = %v", text, got)
		}
	}
}
