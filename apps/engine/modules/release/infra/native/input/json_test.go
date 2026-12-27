package input_test

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	app "github.com/legrch/farol/apps/engine/modules/release/app/services/input"
	release "github.com/legrch/farol/apps/engine/modules/release/domain"
	native "github.com/legrch/farol/apps/engine/modules/release/infra/native/input"
	"reflect"
	"strings"
	"sync"
	"testing"
)

// These disposable values follow installed-update-helper.ts's producer shape.
// They supply parsing evidence only, with no native observation or admission.
func fixture(closed bool) map[string]any {
	r := map[string]any{
		"schema": "farol.installed-update/1", "action": "apply", "home": "/Users/fixture",
		"operationId": strings.Repeat("a", 32),
		"source":      map[string]any{"digest": strings.Repeat("1", 64), "version": "0.2.4", "buildId": strings.Repeat("2", 64)},
		"target":      map[string]any{"digest": strings.Repeat("3", 64), "version": "0.2.5", "buildId": strings.Repeat("4", 64)},
		"drain":       map[string]any{"status": "reconciled", "acceptedSource": strings.Repeat("2", 64), "acceptedTarget": strings.Repeat("4", 64)},
		"pid":         42, "processStart": "Mon Oct 12 12:00:00 2026", "waitSeconds": 30, "relaunch": true,
	}
	if closed {
		r["installLocation"] = "shared"
		r["predecessor"] = map[string]any{
			"kind": "confirmed_closed", "startedAt": "2026-10-12T12:00:00Z", "lastQuitSha256": strings.Repeat("b", 64),
			"stateIdentity": map[string]any{"device": "0", "inode": "123"},
		}
		r["leaseIdentity"] = map[string]any{"device": "1", "inode": "456"}
	}
	return r
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func parse(t *testing.T, raw []byte, want string) release.HelperRequest {
	t.Helper()
	r, err := app.NewRequests(native.JSONDecoder{}).Parse(context.Background(), raw)
	if want == "" {
		if err != nil {
			t.Fatalf("unexpected refusal: %v", err)
		}
		return r
	}
	var failure *app.Failure
	if !errors.As(err, &failure) || failure.Code != want || err.Error() != want || r != (release.HelperRequest{}) {
		t.Fatalf("result/error = %+v / %v, want zero / %s", r, err, want)
	}
	return r
}

func TestProducerShapedRequests(t *testing.T) {
	for _, action := range []string{"apply", "recover", "rollback"} {
		for _, location := range []string{"", "legacy", "shared"} {
			for _, closed := range []bool{false, true} {
				for _, relaunch := range []bool{false, true} {
					t.Run(action+"/"+location+"/"+boolName(closed)+"/"+boolName(relaunch), func(t *testing.T) {
						r := fixture(closed)
						r["action"], r["relaunch"] = action, relaunch
						delete(r, "installLocation")
						if location != "" {
							r["installLocation"] = location
						}
						want := ""
						if action == "rollback" || closed && action == "recover" {
							want = "input"
						}
						got := parse(t, append(marshal(t, r), '\n'), want)
						if want == "" && (got.Action != action || got.PID != 42 || got.Relaunch != relaunch || (got.Predecessor != nil) != closed || (got.InstallLocation != nil) != (location != "")) {
							t.Fatalf("incorrect mapping: %+v", got)
						}
					})
				}
			}
		}
	}
}

func TestSidecarPresentationIsClosedAndLiveRelaunchOnly(t *testing.T) {
	r := fixture(false)
	r["relaunchPresentation"] = "sidecar-only"
	got := parse(t, marshal(t, r), "")
	if got.RelaunchPresentation == nil || *got.RelaunchPresentation != "sidecar-only" {
		t.Fatal("presentation lost")
	}
	for _, value := range []any{nil, true, 1, []any{"sidecar-only"}, "", "primary", "--allow-primary-display"} {
		r["relaunchPresentation"] = value
		parse(t, marshal(t, r), "input")
	}
	r["relaunchPresentation"], r["relaunch"] = "sidecar-only", false
	parse(t, marshal(t, r), "input")
	r = fixture(true)
	r["relaunchPresentation"] = "sidecar-only"
	parse(t, marshal(t, r), "input")
}

func boolName(v bool) string {
	if v {
		return "true"
	}
	return "false"
}

func at(root map[string]any, path []string) map[string]any {
	for _, key := range path {
		root = root[key].(map[string]any)
	}
	return root
}

func TestClosedObjectKeysAndNulls(t *testing.T) {
	paths := [][]string{nil, {"source"}, {"target"}, {"drain"}, {"predecessor"}, {"predecessor", "stateIdentity"}, {"leaseIdentity"}}
	for _, path := range paths {
		t.Run(strings.Join(path, "/"), func(t *testing.T) {
			original := at(fixture(true), path)
			for key := range original {
				t.Run(key, func(t *testing.T) {
					for _, mutation := range []string{"missing", "null", "array", "wrong type"} {
						// Optional top-level members may be absent individually;
						// their pair constraint is app policy, tested separately.
						if mutation == "missing" && len(path) == 0 && (key == "installLocation" || key == "predecessor" || key == "leaseIdentity") {
							continue
						}
						t.Run(mutation, func(t *testing.T) {
							r := fixture(true)
							obj := at(r, path)
							switch mutation {
							case "missing":
								delete(obj, key)
							case "null":
								obj[key] = nil
							case "array":
								obj[key] = []any{}
							case "wrong type":
								obj[key] = true
								if key == "relaunch" {
									obj[key] = "false"
								}
							}
							raw := marshal(t, r)
							if _, err := (native.JSONDecoder{}).Decode(raw); err == nil {
								t.Fatalf("structural decoder accepted %s %s", key, mutation)
							}
							parse(t, raw, "input")
						})
					}
				})
			}
			r := fixture(true)
			at(r, path)["unknown"] = false
			parse(t, marshal(t, r), "input")
		})
	}
}

func TestDuplicateDecodedKeysAtEveryObject(t *testing.T) {
	for _, path := range [][]string{nil, {"source"}, {"target"}, {"drain"}, {"predecessor"}, {"predecessor", "stateIdentity"}, {"leaseIdentity"}} {
		root := fixture(true)
		obj := at(root, path)
		for key := range obj {
			for _, escaped := range []bool{false, true} {
				t.Run(strings.Join(path, "/")+"/"+key+"/"+boolName(escaped), func(t *testing.T) {
					raw, objectRaw := marshal(t, root), marshal(t, obj)
					needle := []byte(`"` + key + `":`)
					duplicate := key
					if escaped {
						duplicate = `\u00` + hexByte(key[0]) + key[1:]
					}
					// The later valid value must never hide an earlier null,
					// whether the duplicate spelling is literal or escaped.
					insertion := []byte(`"` + duplicate + `":null,` + string(needle))
					changed := bytes.Replace(objectRaw, needle, insertion, 1)
					parse(t, bytes.Replace(raw, objectRaw, changed, 1), "input")
				})
			}
		}
	}
}

func hexByte(b byte) string {
	const digits = "0123456789abcdef"
	return string([]byte{digits[b>>4], digits[b&15]})
}

func TestRawEncodingAndNumberHardening(t *testing.T) {
	valid := marshal(t, fixture(false))
	cases := map[string][]byte{
		"empty": nil, "whitespace": []byte(" \t\r\n"), "null": []byte("null"), "array": []byte("[]"), "scalar": []byte("true"),
		"trailing object": append(bytes.Clone(valid), []byte(" {}")...),
		"trailing junk":   append(bytes.Clone(valid), 'x'),
		"truncated":       bytes.TrimSuffix(valid, []byte("}")),
		"invalid UTF8":    bytes.Replace(valid, []byte("0.2.4"), []byte{0xff}, 1),
		"BOM":             append([]byte{0xef, 0xbb, 0xbf}, valid...),
		"deep unknown":    bytes.Replace(valid, []byte(`"action":`), []byte(`"extra":`+strings.Repeat("[", 1000)+`0`+strings.Repeat("]", 1000)+`,"action":`), 1),
	}
	for _, spelling := range []string{"true", "false", "null", `"42"`, "42.0", "4.2e1", "42e0", "-2.0", "1e1000", "9223372036854775808", "-9223372036854775809", "01", "+2", "NaN", "Infinity"} {
		cases["PID "+spelling] = bytes.Replace(valid, []byte(`"pid":42`), []byte(`"pid":`+spelling), 1)
		cases["wait "+spelling] = bytes.Replace(valid, []byte(`"waitSeconds":30`), []byte(`"waitSeconds":`+spelling), 1)
	}
	for _, spelling := range []string{`"\ud800"`, `"\udfff"`, `"\ud800x"`, `"\ud800\u0041"`, `"\udc00\ud800"`, `"\ud800\ud800"`, `"\uZZZZ"`, `"\q"`, `"\u123"`, "\"literal\nnewline\""} {
		cases["Unicode "+spelling] = bytes.Replace(valid, []byte(`"0.2.4"`), []byte(spelling), 1)
	}
	for name, raw := range cases {
		t.Run(name, func(t *testing.T) { parse(t, raw, "input") })
	}
	for _, spelling := range []string{`"\ud83d\ude00"`, `"😀"`, `"�"`, `"\uFFFD"`, `"a\"b"`, `"a\\ud800"`, `"a\/b"`, `"\u0000"`} {
		t.Run("valid escape "+spelling, func(t *testing.T) {
			parse(t, bytes.Replace(valid, []byte(`"0.2.4"`), []byte(spelling), 1), "")
		})
	}
}

func TestRawBounds(t *testing.T) {
	raw := marshal(t, fixture(true))
	max := append(bytes.Clone(raw), bytes.Repeat([]byte(" "), 8192-len(raw))...)
	parse(t, max, "")
	for _, oversized := range [][]byte{append(bytes.Clone(max), ' '), bytes.Repeat([]byte("x"), 8193)} {
		if _, err := (native.JSONDecoder{}).Decode(oversized); err == nil {
			t.Fatal("decoder accepted oversized input")
		}
		parse(t, oversized, "input")
	}
}

func TestStructuralBeforeSemanticAndSemanticOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
		want string
	}{
		{"acceptance before PID", func(r map[string]any) { r["pid"] = 1; at(r, []string{"drain"})["status"] = "no" }, "acceptance"},
		{"structural integer before acceptance", func(r map[string]any) { r["pid"] = 42.5; at(r, []string{"drain"})["status"] = "no" }, "input"},
		{"structural relaunch before acceptance", func(r map[string]any) { r["relaunch"] = nil; at(r, []string{"drain"})["status"] = "no" }, "input"},
		{"proof before acceptance", func(r map[string]any) { delete(r, "leaseIdentity"); at(r, []string{"drain"})["status"] = "no" }, "input"},
		{"lease alone", func(r map[string]any) { delete(r, "predecessor") }, "input"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := fixture(true)
			tc.edit(r)
			parse(t, marshal(t, r), tc.want)
		})
	}
}

func TestConcurrentIndependentDecode(t *testing.T) {
	raw := marshal(t, fixture(true))
	s := app.NewRequests(native.JSONDecoder{})
	var wg sync.WaitGroup
	for range 24 {
		wg.Go(func() {
			r, err := s.Parse(context.Background(), raw)
			if err != nil || r.Predecessor == nil || *r.InstallLocation != "shared" {
				t.Errorf("decode failed: %v", err)
				return
			}
			*r.InstallLocation = "changed"
			r.Predecessor.StateIdentity.Inode = "changed"
			r.LeaseIdentity.Device = "changed"
		})
	}
	wg.Wait()
}

func TestDecoderOwnsOnlyStructure(t *testing.T) {
	r := fixture(true)
	r["schema"], r["action"], r["home"], r["operationId"] = "other", "other", "relative", "short"
	r["pid"], r["waitSeconds"], r["installLocation"] = -1, 121, "other"
	at(r, []string{"source"})["version"] = ""
	at(r, []string{"predecessor"})["kind"] = "other"
	got, err := (native.JSONDecoder{}).Decode(marshal(t, r))
	if err != nil || got.Schema != "other" || got.PID != -1 || got.WaitSeconds != 121 || *got.InstallLocation != "other" || got.Predecessor.Kind != "other" {
		t.Fatalf("decoder imposed app semantics or mapped incorrectly: %+v / %v", got, err)
	}
}

//go:embed testdata/old-parser.json
var oldParserVectors []byte

func TestStaticOldParserOracle(t *testing.T) {
	// Python ran only during fixture preparation. Neither this test nor the
	// decoder launches it. The fixture states every deliberate refusal delta.
	var corpus struct {
		SourceSHA256 string `json:"sourceSHA256"`
		Vectors      []struct {
			Name, RawBase64, Previous, Expected, Classification string
		}
	}
	if err := json.Unmarshal(oldParserVectors, &corpus); err != nil {
		t.Fatal(err)
	}
	if corpus.SourceSHA256 != "9bd3bf1e06984deeae37cdc61c30063d01b466d26a518952c599fba9c1142c02" || len(corpus.Vectors) != 48 {
		t.Fatal("unexpected oracle provenance or vector count")
	}
	for _, vector := range corpus.Vectors {
		t.Run(vector.Name, func(t *testing.T) {
			if (vector.Previous == vector.Expected) != (vector.Classification == "parity") {
				t.Fatal("unclassified oracle difference")
			}
			raw, err := base64.StdEncoding.DecodeString(vector.RawBase64)
			if err != nil {
				t.Fatal(err)
			}
			code := vector.Expected
			if code == "accepted" {
				code = ""
			}
			parse(t, raw, code)
		})
	}
}

func FuzzDecode(f *testing.F) {
	// No effects or subprocesses: fuzzing exercises only the bounded decoder.
	f.Add([]byte(`{}`))
	f.Add([]byte(`{"schema":"\ud800"}`))
	valid, err := json.Marshal(fixture(true))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(valid)
	f.Fuzz(func(t *testing.T, raw []byte) {
		r, err := (native.JSONDecoder{}).Decode(raw)
		if err != nil && (err.Error() != "input" || r != (release.HelperRequest{})) {
			t.Fatal("decoder disclosed input or returned a partial result")
		}
	})
}

func TestStagedIdentityBindsOnlyApply(t *testing.T) {
	input := fixture(false)
	input["stagedIdentity"] = map[string]string{"birthtimeNs": "123", "device": "1", "inode": "987"}
	got := parse(t, marshal(t, input), "")
	if got.StagedBirth != "123" || got.StagedIdentity != (release.HelperIdentity{Device: "1", Inode: "987"}) {
		t.Fatal(got.StagedIdentity)
	}
	input["action"] = "recover"
	parse(t, marshal(t, input), "input")
	input["action"] = "apply"
	for _, value := range []any{
		nil,
		map[string]string{"device": "1", "inode": "987"},
		map[string]string{"device": "1", "inode": "987", "birthtimeNs": "00"},
		map[string]string{"birthtimeNs": "123", "device": "", "inode": ""},
		map[string]string{"birthtimeNs": "123", "device": "1", "inode": "0"},
		map[string]string{"birthtimeNs": "123", "device": "01", "inode": "2"},
		map[string]any{"birthtimeNs": "123", "device": "1", "inode": 2},
	} {
		input["stagedIdentity"] = value
		parse(t, marshal(t, input), "input")
	}
}

func TestEncodeClosed(t *testing.T) {
	wire := fixture(true)
	wire["relaunch"] = false
	wire["stagedIdentity"] = map[string]string{"device": "1", "inode": "987", "birthtimeNs": "123"}
	original, err := (native.JSONDecoder{}).Decode(marshal(t, wire))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := native.EncodeClosed(original)
	if err != nil {
		t.Fatal(err)
	}
	got, err := (native.JSONDecoder{}).Decode(raw)
	if err != nil || !reflect.DeepEqual(got, original) {
		t.Fatalf("round trip: %+v / %v", got, err)
	}

	for _, tc := range []struct {
		name string
		edit func(*release.HelperRequest)
	}{
		{"missing location", func(r *release.HelperRequest) { r.InstallLocation = nil }},
		{"missing predecessor", func(r *release.HelperRequest) { r.Predecessor = nil }},
		{"missing lease", func(r *release.HelperRequest) { r.LeaseIdentity = nil }},
		{"missing staged identity", func(r *release.HelperRequest) { r.StagedIdentity = release.HelperIdentity{} }},
		{"missing staged birth", func(r *release.HelperRequest) { r.StagedBirth = "" }},
		{"relaunch", func(r *release.HelperRequest) { r.Relaunch = true }},
		{"presentation", func(r *release.HelperRequest) { s := "sidecar-only"; r.RelaunchPresentation = &s }},
		{"wrong action", func(r *release.HelperRequest) { r.Action = "recover" }},
		{"invalid UTF8", func(r *release.HelperRequest) { r.Home = string([]byte{0xff}) }},
		{"oversized", func(r *release.HelperRequest) { r.Home = strings.Repeat("x", 8192) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := original
			tc.edit(&r)
			if result, err := native.EncodeClosed(r); err == nil || result != nil {
				t.Fatalf("accepted: %q / %v", result, err)
			}
		})
	}
}

// live-request.json holds the bytes that a stand-in helper read from its request
// channel when startInstalledUpdateHelper of the desktop started it with
// applyRequest for three launches; only the home of the account was replaced.
//
//go:embed testdata/live-request.json
var liveRequests []byte

func TestEncodeLiveIsTheRequestOfTheDesktop(t *testing.T) {
	var rows []struct{ Name, Bytes string }
	if err := json.Unmarshal(liveRequests, &rows); err != nil || len(rows) != 3 {
		t.Fatal(len(rows), err)
	}
	location, aside := "shared", "sidecar-only"
	x := strings.Repeat
	base := release.HelperRequest{
		Schema: "farol.installed-update/1", Action: "apply", Home: "/Users/fixture", InstallLocation: &location,
		OperationID: "0123456789abcdef0123456789abcdef",
		Source:      release.HelperBuild{Digest: x("a", 64), Version: "0.5.35", BuildID: x("c", 64)},
		Target:      release.HelperBuild{Digest: x("b", 64), Version: "0.5.36-beta.1", BuildID: x("d", 64)},
		Drain:       release.HelperDrain{Status: "reconciled", AcceptedSource: x("c", 64), AcceptedTarget: x("d", 64)},
		PID:         4321, ProcessStart: "Sat Dec 27 10:11:12 2026 <é & 𝛼>", WaitSeconds: 120, Relaunch: true,
		StagedIdentity: release.HelperIdentity{Device: "16777234", Inode: "4242"}, StagedBirth: "1766000000123456789",
	}
	legacy := "legacy"
	beside, quit := base, base
	beside.RelaunchPresentation, beside.InstallLocation = &aside, &legacy
	quit.Relaunch = false
	for i, request := range []release.HelperRequest{base, beside, quit} {
		want, err := base64.StdEncoding.DecodeString(rows[i].Bytes)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := native.EncodeLive(request); err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s: %v\n got %s\nwant %s", rows[i].Name, err, got, want)
		}
	}
	for name, edit := range map[string]func(*release.HelperRequest){
		"no location":        func(r *release.HelperRequest) { r.InstallLocation = nil },
		"no staged identity": func(r *release.HelperRequest) { r.StagedIdentity = release.HelperIdentity{} },
		"no staged birth":    func(r *release.HelperRequest) { r.StagedBirth = "" },
		"recovery":           func(r *release.HelperRequest) { r.Action = "recover" },
		"presented quit":     func(r *release.HelperRequest) { r.Relaunch, r.RelaunchPresentation = false, &aside },
		"lease":              func(r *release.HelperRequest) { r.LeaseIdentity = &release.HelperIdentity{Device: "1", Inode: "2"} },
		"not UTF-8":          func(r *release.HelperRequest) { r.Home = "/" + string([]byte{0xff}) },
		"oversized":          func(r *release.HelperRequest) { r.Home = "/" + x("x", 8192) },
	} {
		r := base
		edit(&r)
		if got, err := native.EncodeLive(r); err == nil {
			t.Errorf("%s: encoded %s", name, got)
		}
	}
}
