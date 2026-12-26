package selection

import (
	"encoding/json"
	"maps"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/release/domain/document"
	"github.com/legrch/farol/apps/engine/modules/release/domain/signature"
)

// The replay of the language-neutral table shared with the TypeScript owners.
// What a row means is stated in its `about`; this runner adds no expectation.

const caseTable = "../../../../../../tests/fixtures/release-selection-cases.json"

type written struct {
	JSON any     `json:"json"`
	Text *string `json:"text"`
}

func (w written) bytes(t *testing.T) []byte {
	t.Helper()
	if w.Text != nil {
		return []byte(*w.Text)
	}
	data, err := json.Marshal(w.JSON)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// work is an operation as a record names it; only its target matters here.
type work struct {
	OperationID string `json:"operationId"`
	Source      any    `json:"source"`
	Target      struct {
		Digest  string `json:"digest"`
		Version string `json:"version"`
		BuildID string `json:"buildId"`
	} `json:"target"`
}

func (w *work) target() *Target {
	if w == nil {
		return nil
	}
	target := Target(w.Target)
	return &target
}

type cases struct {
	Schema   string         `json:"schema"`
	About    []string       `json:"about"`
	Values   map[string]any `json:"values"`
	Versions []struct {
		Left  string `json:"left"`
		Right string `json:"right"`
		Order *int   `json:"order"`
	} `json:"versions"`
	Channels []struct {
		Version string    `json:"version"`
		Holds   []Channel `json:"holds"`
	} `json:"channels"`
	Manifests []struct {
		Name string `json:"name"`
		written
		Expect string `json:"expect"`
	} `json:"manifests"`
	Searches []struct {
		Name      string `json:"name"`
		Find      string `json:"find"`
		Installed struct {
			Version      string `json:"version"`
			BuildVersion string `json:"buildVersion"`
		} `json:"installed"`
		Channel Channel `json:"channel"`
		Answers []struct {
			URL string `json:"url"`
			written
			FinalURL  *string  `json:"finalUrl"`
			Redirects []string `json:"redirects"`
			Refusal   Refusal  `json:"refusal"`
			RetryAt   int64    `json:"retryAt"`
			Threw     bool     `json:"threw"`
		} `json:"answers"`
		Expect map[string]any `json:"expect"`
	} `json:"searches"`
	Records []struct {
		Name string `json:"name"`
		JSON struct {
			Schema      string          `json:"schema"`
			Handle      string          `json:"handle"`
			Notes       string          `json:"notes"`
			DownloadID  string          `json:"downloadId"`
			Manifest    json.RawMessage `json:"manifest"`
			Operation   *work           `json:"operation"`
			Preparation *work           `json:"preparation"`
			Released    bool            `json:"archiveReleased"`
			Helper      any             `json:"helper"`
		} `json:"json"`
		Running struct {
			Version          string `json:"version"`
			BuildVersion     string `json:"buildVersion"`
			UpdateChannel    string `json:"updateChannel"`
			BuildID          string `json:"buildId"`
			SourceCommit     string `json:"sourceCommit"`
			SourceTreeDigest string `json:"sourceTreeDigest"`
			Artifact         string `json:"artifact"`
		} `json:"running"`
		Downloading bool           `json:"downloading"`
		Expect      map[string]any `json:"expect"`
	} `json:"records"`
}

func readJSON(t *testing.T, data []byte, into any) {
	t.Helper()
	reader := json.NewDecoder(strings.NewReader(string(data)))
	reader.DisallowUnknownFields()
	if err := reader.Decode(into); err != nil {
		t.Fatal(err)
	}
}

func loadCases(t *testing.T) cases {
	t.Helper()
	data, err := os.ReadFile(caseTable)
	if err != nil {
		t.Fatal(err)
	}
	named := strings.NewReplacer("<product>", "Farol", "<bundleId>", "io.github.legrch.farol").Replace(string(data))
	var raw map[string]any
	readJSON(t, []byte(named), &raw)
	values, _ := raw["values"].(map[string]any)
	delete(raw, "values")
	resolved, err := json.Marshal(resolve(t, values, raw))
	if err != nil {
		t.Fatal(err)
	}
	var loaded cases
	readJSON(t, resolved, &loaded)
	if loaded.Schema != "farol.release-selection-cases/1" {
		t.Fatalf("schema %q", loaded.Schema)
	}
	for name, rows := range map[string]int{"versions": len(loaded.Versions), "channels": len(loaded.Channels), "manifests": len(loaded.Manifests), "searches": len(loaded.Searches), "records": len(loaded.Records)} {
		if rows == 0 {
			t.Fatalf("no %s", name)
		}
	}
	return loaded
}

// resolve replaces names, changed values and repeats. A misspelled name fails.
func resolve(t *testing.T, values map[string]any, node any) any {
	t.Helper()
	switch node := node.(type) {
	case string:
		name, named := strings.CutPrefix(node, "$")
		if !named {
			return node
		}
		value, ok := values[name]
		if !ok {
			t.Fatalf("no value %s", node)
		}
		return resolve(t, values, value)
	case []any:
		list := make([]any, 0, len(node))
		for _, entry := range node {
			repeat, _ := entry.(map[string]any)
			count, repeated := repeat["count"].(float64)
			if !repeated {
				list = append(list, resolve(t, values, entry))
				continue
			}
			value, _ := resolve(t, values, repeat["repeat"]).(map[string]any)
			for index := range int(count) {
				each := maps.Clone(value)
				each["id"] = repeat["id"].(float64) + float64(index)
				list = append(list, each)
			}
		}
		return list
	case map[string]any:
		object := map[string]any{}
		if name, ok := node["use"].(string); ok {
			object = maps.Clone(resolve(t, values, "$"+name).(map[string]any))
			if set, ok := node["set"]; ok {
				maps.Copy(object, resolve(t, values, set).(map[string]any))
			}
			dropped, _ := node["drop"].([]any)
			for _, key := range dropped {
				delete(object, key.(string))
			}
			return object
		}
		for key, value := range node {
			object[key] = resolve(t, values, value)
		}
		return object
	}
	return node
}

// same compares a value of this package with what the table expects of it.
func same(t *testing.T, got, want any) {
	t.Helper()
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	var plain any
	readJSON(t, data, &plain)
	if !reflect.DeepEqual(plain, want) {
		t.Fatalf("got  %s\nwant %v", data, want)
	}
}

func TestSharedVersions(t *testing.T) {
	loaded := loadCases(t)
	for _, row := range loaded.Versions {
		order, ok := Compare(row.Left, row.Right)
		back, _ := Compare(row.Right, row.Left)
		if ok != (row.Order != nil) || ok && (order != *row.Order || back != -order) {
			t.Errorf("%q and %q: %d %d %t", row.Left, row.Right, order, back, ok)
		}
	}
	for _, row := range loaded.Channels {
		held := []Channel{}
		for _, channel := range []Channel{Stable, OwnerBeta} {
			if channel.Holds(row.Version) {
				held = append(held, channel)
			}
		}
		if !slices.Equal(held, row.Holds) {
			t.Errorf("%q: %v", row.Version, held)
		}
	}
}

func TestSharedManifests(t *testing.T) {
	for _, row := range loadCases(t).Manifests {
		t.Run(row.Name, func(t *testing.T) {
			data := row.bytes(t)
			value, ok := document.Decode(data)
			if !ok {
				t.Fatal("not JSON")
			}
			manifest, refusal := published(value, signature.Pin{})
			kept, local := ReadManifest(data, signature.Pin{})
			switch row.Expect {
			case "published":
				if refusal != "" || !local || kept != manifest {
					t.Fatalf("refused: %q %t", refusal, local)
				}
				var want any
				readJSON(t, data, &want)
				same(t, manifest, want)
			case "retained":
				if refusal != ManifestInvalid || !local {
					t.Fatalf("%q %t", refusal, local)
				}
			default:
				if refusal != Refusal(row.Expect) || local || manifest != (Manifest{}) || kept != (Manifest{}) {
					t.Fatalf("%q %t", refusal, local)
				}
			}
		})
	}
}

func TestSharedSearches(t *testing.T) {
	for _, row := range loadCases(t).Searches {
		t.Run(row.Name, func(t *testing.T) {
			begin := map[string]func(Installed, Channel, signature.Pin) *Search{"newer": Newer, "own": Own}[row.Find]
			search := begin(Installed{Version: row.Installed.Version, BuildVersion: row.Installed.BuildVersion}, row.Channel, signature.Pin{})
			for _, answer := range row.Answers {
				read, open := search.Next()
				if _, over := search.Result(); !open || over || read.URL != answer.URL {
					t.Fatalf("asks %+v (%t), the table answers %s", read, open, answer.URL)
				}
				page := strings.HasPrefix(read.URL, "https://api.github.com/")
				if limit := map[bool]int64{true: 4_194_304, false: 16_384}[page]; read.Limit != limit || read.Redirected == page {
					t.Fatalf("asks %+v", read)
				}
				given := Answer{FinalURL: answer.URL, Redirects: answer.Redirects, Refusal: answer.Refusal, RetryAt: answer.RetryAt}
				switch {
				case answer.Threw:
					given.Refusal = "thrown"
				case answer.Refusal == "":
					given.Body = answer.bytes(t)
				}
				if answer.FinalURL != nil {
					given.FinalURL = *answer.FinalURL
				}
				search.Take(given)
			}
			result, over := search.Result()
			if read, open := search.Next(); !over || open {
				t.Fatalf("still asks %+v", read)
			}
			got := map[string]any{}
			switch {
			case result.Refusal != "":
				got["code"] = result.Refusal
				if result.RetryAt != 0 {
					got["retryAt"] = result.RetryAt
				}
			case result.Candidate != nil:
				got["candidate"] = result.Candidate
			case result.Own != nil:
				got["own"] = result.Own
			default:
				got["none"] = true
			}
			same(t, got, any(row.Expect))
		})
	}
}

func TestSharedRecords(t *testing.T) {
	channels := map[string]Channel{"github-stable": Stable, "github-owner-beta": OwnerBeta}
	for _, row := range loadCases(t).Records {
		t.Run(row.Name, func(t *testing.T) {
			running := Running{
				Installed: Installed{Version: row.Running.Version, BuildVersion: row.Running.BuildVersion},
				Channel:   channels[row.Running.UpdateChannel], BuildID: row.Running.BuildID,
				SourceCommit: row.Running.SourceCommit, SourceTreeDigest: row.Running.SourceTreeDigest,
				Artifact: row.Running.Artifact,
			}
			got := map[string]any{}
			kept, refusal := Readmit(Saved{
				Handle: row.JSON.Handle, Manifest: row.JSON.Manifest,
				Operation: row.JSON.Operation.target(), Preparation: row.JSON.Preparation.target(),
				Helper: row.JSON.Helper != nil, Released: row.JSON.Released,
			}, signature.Pin{})
			if refusal == "" && kept.Superseded(running, row.Downloading) {
				got["superseded"] = true
			} else if refusal == "" {
				refusal = kept.Offered(running)
				got["offered"] = true
			}
			if refusal != "" {
				got = map[string]any{"code": refusal}
			}
			same(t, got, any(row.Expect))
		})
	}
}
