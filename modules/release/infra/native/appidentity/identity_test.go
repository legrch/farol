package appidentity

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
)

const testVersion = "1.2.3-preview.4"

var testID = strings.Repeat("a", 64)

func xmlDoc(extra string) []byte {
	return []byte(`<plist version="1.0"><dict><key>CFBundleIdentifier</key><string>io.github.legrch.farol</string><key>CFBundleShortVersionString</key><string>1.2.3</string>` + extra + `</dict></plist>`)
}
func jsonDoc(extra string) []byte {
	return []byte(`{"bundleId":"io.github.legrch.farol","version":"1.2.3-preview.4","buildId":"` + testID + `"` + extra + `}`)
}
func wantCode(t *testing.T, err error, code Code) {
	t.Helper()
	var e *Error
	if !errors.As(err, &e) || e.Code != code || err.Error() != string(code) {
		t.Fatalf("got %v, want %s", err, code)
	}
}
func fixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, e := os.ReadFile("testdata/" + name)
	if e != nil {
		t.Fatal(e)
	}
	return raw
}

// These static fixtures were emitted and roundtripped by Python 3 plistlib/json,
// not this implementation. They exercise accepted scalar/collection projection;
// they do not establish signing, native-host or installed-route acceptance.
func TestIndependentOracleFixtures(t *testing.T) {
	for _, name := range []string{"oracle.xml", "oracle.bplist", "oracle-uid.bplist", "oracle-utf16.xml", "oracle-padded.bplist", "oracle-signed128.bplist", "oracle-width3.bplist"} {
		t.Run(name, func(t *testing.T) {
			if e := Verify(context.Background(), fixture(t, name), fixture(t, "oracle.json"), testVersion, testID); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestIdentityProjection(t *testing.T) {
	for _, tc := range []struct {
		name string
		p, j []byte
		code Code
	}{
		{"bundle", bytes.Replace(xmlDoc(""), []byte(bundle), []byte("foreign"), 1), jsonDoc(""), BundleMismatch},
		{"short", bytes.Replace(xmlDoc(""), []byte("1.2.3"), []byte(testVersion), 1), jsonDoc(""), BundleMismatch},
		{"plist type", bytes.Replace(xmlDoc(""), []byte("<string>1.2.3</string>"), []byte("<array/>"), 1), jsonDoc(""), BundleMismatch},
		{"missing plist", []byte("<plist><dict/></plist>"), jsonDoc(""), BundleMismatch},
		{"json full version", xmlDoc(""), bytes.Replace(jsonDoc(""), []byte(testVersion), []byte("1.2.3"), 1), BuildMismatch},
		{"json build", xmlDoc(""), bytes.Replace(jsonDoc(""), []byte(testID), []byte(strings.Repeat("b", 64)), 1), BuildMismatch},
		{"json bundle", xmlDoc(""), bytes.Replace(jsonDoc(""), []byte(bundle), []byte("foreign"), 1), BuildMismatch},
		{"missing json", xmlDoc(""), []byte("{}"), BuildMismatch},
		{"plist top array", []byte("<plist><array/></plist>"), jsonDoc(""), InvalidPlist},
		{"json top array", xmlDoc(""), []byte("[]"), InvalidJSON},
	} {
		t.Run(tc.name, func(t *testing.T) {
			wantCode(t, Verify(context.Background(), tc.p, tc.j, testVersion, testID), tc.code)
		})
	}
	for _, v := range []string{"null", "true", "1", "[]", "{}"} {
		j := bytes.Replace(jsonDoc(""), []byte(`"`+testVersion+`"`), []byte(v), 1)
		wantCode(t, Verify(context.Background(), xmlDoc(""), j, testVersion, testID), BuildMismatch)
	}
}

func TestReleaseBuildVersionMatchesBothDocuments(t *testing.T) {
	plist := xmlDoc(`<key>CFBundleVersion</key><string>76</string>`)
	build := jsonDoc(`,"buildVersion":"76"`)
	if err := VerifyRelease(context.Background(), plist, build, testVersion, testID, "76"); err != nil {
		t.Fatal(err)
	}
	wantCode(t, VerifyRelease(context.Background(), plist, build, testVersion, testID, "75"), BundleMismatch)
	wantCode(t, VerifyRelease(context.Background(), xmlDoc(""), build, testVersion, testID, "76"), BundleMismatch)
	wantCode(t, VerifyRelease(context.Background(), plist, jsonDoc(""), testVersion, testID, "76"), BuildMismatch)
	wantCode(t, VerifyRelease(context.Background(), plist, build, testVersion, testID, ""), InvalidInput)
}

func TestInputAndDocumentBounds(t *testing.T) {
	wantCode(t, Verify(nil, xmlDoc(""), jsonDoc(""), testVersion, testID), InvalidInput)
	for _, v := range []string{"", strings.Repeat("😀", 129), string([]byte{255})} {
		wantCode(t, Verify(context.Background(), xmlDoc(""), jsonDoc(""), v, testID), InvalidInput)
	}
	for _, id := range []string{"", strings.Repeat("A", 64), strings.Repeat("a", 63), strings.Repeat("z", 64)} {
		wantCode(t, Verify(context.Background(), xmlDoc(""), jsonDoc(""), testVersion, id), InvalidInput)
	}
	for _, n := range []int{0, 65537} {
		wantCode(t, Verify(context.Background(), make([]byte, n), jsonDoc(""), testVersion, testID), Limit)
		wantCode(t, Verify(context.Background(), xmlDoc(""), make([]byte, n), testVersion, testID), Limit)
	}
	p, j := xmlDoc(""), jsonDoc("")
	p = append(p, bytes.Repeat([]byte(" "), 65536-len(p))...)
	j = append(j, bytes.Repeat([]byte(" "), 65536-len(j))...)
	if e := Verify(context.Background(), p, j, testVersion, testID); e != nil {
		t.Fatal(e)
	}
	// Version limit counts Unicode scalar values rather than UTF-8 bytes.
	v := strings.Repeat("😀", 128)
	p = bytes.Replace(xmlDoc(""), []byte("1.2.3"), []byte(v), 1)
	j = bytes.Replace(jsonDoc(""), []byte(testVersion), []byte(v), 1)
	if e := Verify(context.Background(), p, j, v, testID); e != nil {
		t.Fatal(e)
	}
}
func TestDepthBounds(t *testing.T) {
	for _, depth := range []int{127, 128} {
		p := xmlDoc(`<key>deep</key>` + strings.Repeat("<array>", depth) + `<true/>` + strings.Repeat("</array>", depth))
		e := Verify(context.Background(), p, jsonDoc(""), testVersion, testID)
		if depth == 127 {
			if e != nil {
				t.Fatal(e)
			}
		} else {
			wantCode(t, e, Limit)
		}
		j := jsonDoc(`,"deep":` + strings.Repeat("[", depth) + `true` + strings.Repeat("]", depth))
		e = Verify(context.Background(), xmlDoc(""), j, testVersion, testID)
		if depth == 127 {
			if e != nil {
				t.Fatal(e)
			}
		} else {
			wantCode(t, e, Limit)
		}
	}
}

// A deterministic context becomes canceled during parsing, without timing races.
type stepContext struct {
	context.Context
	n int
}

func (c *stepContext) Err() error {
	c.n--
	if c.n <= 0 {
		return context.Canceled
	}
	return nil
}
func TestCancellationAndConcurrentCalls(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	wantCode(t, Verify(ctx, xmlDoc(""), jsonDoc(""), testVersion, testID), Canceled)
	for _, p := range [][]byte{xmlDoc(`<key>a</key><array>` + strings.Repeat(`<true/>`, 100) + `</array>`), fixture(t, "oracle.bplist")} {
		wantCode(t, Verify(&stepContext{Context: context.Background(), n: 30}, p, jsonDoc(""), testVersion, testID), Canceled)
	}
	j := jsonDoc(`,"array":[` + strings.Repeat(`true,`, 100) + `true]`)
	wantCode(t, Verify(&stepContext{Context: context.Background(), n: 100}, xmlDoc(""), j, testVersion, testID), Canceled)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 20 {
				if e := Verify(context.Background(), xmlDoc(""), jsonDoc(""), testVersion, testID); e != nil {
					t.Error(e)
				}
			}
		})
	}
	wg.Wait()
}
