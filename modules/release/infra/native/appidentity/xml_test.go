package appidentity

import (
	"context"
	"encoding/binary"
	"testing"
	"unicode/utf16"
)

func TestStrictXML(t *testing.T) {
	for _, extra := range []string{
		`<key>CFBundleIdentifier</key><string>io.github.legrch.farol</string>`,
		`<key>CFBundleIdentifi&#101;r</key><string>io.github.legrch.farol</string>`,
		`<key>x</key><integer>abc</integer>`, `<key>x</key><integer>0x-1</integer>`, `<key>x</key><real>0x1p2</real>`, `<key>x</key><date>0000-01-01T00:00:00Z</date>`, `<key>x</key><real>NaN</real>`, `<key>x</key><real>1e999</real>`, `<key>x</key><true>yes</true>`,
		`<key>x</key><data>!@</data>`, `<key>x</key><date>2026-99-99T00:00:00Z</date>`, `<key>x</key><string>&evil;</string>`,
		`<key>x</key><dict><key>k</key><true/><key>k</key><false/></dict>`, `<key>x</key><string><true/></string>`, `<key>x</key><null/>`, `<key>x</key>`,
		`<key>x</key><string xmlns="foreign">v</string>`, `<key>x</key><string a="b">v</string>`, `<key>x</key><string>` + string([]byte{255}) + `</string>`,
	} {
		wantCode(t, Verify(context.Background(), xmlDoc(extra), jsonDoc(""), testVersion, testID), InvalidPlist)
	}
	for _, prefix := range []string{`<!DOCTYPE plist [<!ENTITY evil "expanded">]>`, `<!DOCTYPE plist SYSTEM "http://example.test/remote">`, `<?custom value?>`, `<?xml?>`, `<?xml version="1.0" version="1.0"?>`, `<?xml version="1.0" encoding="UTF-16"?>`, `<?xml version="1.0"?><?xml version="1.0"?>`, ` <?xml version="1.0"?>`, `<?xml version="1.0" standalone="maybe"?>`, `<?xml version="1.0" encoding="ISO-8859-1"?>`} {
		wantCode(t, Verify(context.Background(), append([]byte(prefix), xmlDoc("")...), jsonDoc(""), testVersion, testID), InvalidPlist)
	}
	wantCode(t, Verify(context.Background(), append(xmlDoc(""), xmlDoc("")...), jsonDoc(""), testVersion, testID), InvalidPlist)
	for _, prefix := range []string{`<?xml version='1.0' encoding='UTF-8' standalone='yes'?>`, `<!DOCTYPE plist PUBLIC '-//Apple//DTD PLIST 1.0//EN' 'http://www.apple.com/DTDs/PropertyList-1.0.dtd'>`} {
		if e := Verify(context.Background(), append([]byte(prefix), xmlDoc("")...), jsonDoc(""), testVersion, testID); e != nil {
			t.Fatal(e)
		}
	}
	wantCode(t, Verify(context.Background(), append([]byte("\u00a0"), xmlDoc("")...), jsonDoc(""), testVersion, testID), InvalidPlist)

	if e := Verify(context.Background(), append([]byte{0xef, 0xbb, 0xbf}, xmlDoc(`<key>scalar</key><array><integer>0xFF</integer><real>-1.5</real><date>2026-10-15T12:00:00Z</date><data>AP8=</data><true/><false/><string>&amp;é😀</string></array>`)...), jsonDoc(""), testVersion, testID); e != nil {
		t.Fatal(e)
	}
	for _, be := range []bool{false, true} {
		u := utf16.Encode([]rune(string(xmlDoc(""))))
		raw := []byte{0xff, 0xfe}
		var order binary.AppendByteOrder = binary.LittleEndian
		if be {
			raw = []byte{0xfe, 0xff}
			order = binary.BigEndian
		}
		for _, c := range u {
			raw = order.AppendUint16(raw, c)
		}
		if e := Verify(context.Background(), raw, jsonDoc(""), testVersion, testID); e != nil {
			t.Fatal(e)
		}
		wantCode(t, Verify(context.Background(), append(raw, 0), jsonDoc(""), testVersion, testID), InvalidPlist)
	}
}
