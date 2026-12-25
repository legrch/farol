package lease

import (
	"reflect"
	"strings"
	"testing"
)

const started = "Fri Nov 20 10:00:00 2026"

func at(value int64) *int64 { return &value }

func listed() Lease {
	text := started
	first := New(Child{PID: 5000, Started: &text, StartedAt: at(100_000)}, "/root/github-updates/a.zip", nil, 200_000)
	return first.Announce(200_001).List(6000, 200_002)
}

func TestARevisionLeavesTheOneBeforeAlone(t *testing.T) {
	before := listed()
	text := started
	after := before.Identify(Child{PID: 6000, Started: &text, StartedAt: at(200_000)}, 200_003).List(6001, 200_004)
	if before.Children[0].Started != nil || len(before.Children) != 1 || len(after.Children) != 2 || after.Children[0].Started == nil {
		t.Fatalf("before %+v, after %+v", before, after)
	}
}

func TestDecodeTakesWhatEncodeWrites(t *testing.T) {
	zone := "Europe/<Lisbon>"
	l := listed()
	l.Zone = &zone
	data, err := l.Encode()
	if err != nil || !strings.Contains(string(data), zone) {
		t.Fatalf("%s %v", data, err)
	}
	if got, ok := Decode(data); !ok || !reflect.DeepEqual(got, l) {
		t.Fatalf("%+v %t", got, ok)
	}
}

func TestDecodeRefusesAnyOtherRecord(t *testing.T) {
	data, err := listed().Encode()
	if err != nil {
		t.Fatal(err)
	}
	for from, to := range map[string]string{
		`{"schema"`:                    `{"more":1,"schema"`,
		`"zone":null,`:                 ``,
		`"zone":null`:                  `"zone":1`,
		`"ownerPid":5000`:              `"ownerPid":1`,
		`"ownerStartedAtMs":100000`:    `"ownerStartedAtMs":-1`,
		`"createdAt":200000`:           `"createdAt":0.5`,
		`"phase":"spawned"`:            `"phase":"ended"`,
		started:                        "yesterday",
		`"/root/github-updates/a.zip"`: `""`,
		`"pid":6000`:                   `"pid":"6000"`,
		`"processStart":null`:          `"processStart":""`,
		`"startedAtMs":null`:           `"startedAtMs":null,"more":1`,
		`"children":[{`:                `"children":[null,{`,
	} {
		changed := strings.Replace(string(data), from, to, 1)
		if changed == string(data) {
			t.Fatalf("%q is not in the record", from)
		}
		if _, ok := Decode([]byte(changed)); ok {
			t.Errorf("decoded %s", changed)
		}
	}
	many := listed()
	for range maxChildren {
		many = many.List(7000, 200_002)
	}
	if data, err := many.Encode(); err != nil {
		t.Fatal(err)
	} else if _, ok := Decode(data); ok {
		t.Error("decoded a lease of too many children")
	}
}

func TestConsistent(t *testing.T) {
	if !listed().Consistent("/root", 200_002) {
		t.Fatal("a lease that Farol wrote does not hold together")
	}
	for name, change := range map[string]func(*Lease){
		"a handle beside the root":       func(l *Lease) { l.Handle = "/rooted/a.zip" },
		"the root itself":                func(l *Lease) { l.Handle = "/root/" },
		"a handle out of the root":       func(l *Lease) { l.Handle = "/root/../a.zip" },
		"a relative handle":              func(l *Lease) { l.Handle = "root/a.zip" },
		"written before it was made":     func(l *Lease) { l.UpdatedAt = 1 },
		"written later than now":         func(l *Lease) { l.UpdatedAt = 200_002 + clockSkew + 1 },
		"made before its owner":          func(l *Lease) { l.OwnerStartedAt = at(200_000 + startSkew + 1) },
		"a child before its owner":       func(l *Lease) { l.Children[0].StartedAt = at(100_000 - startSkew - 1) },
		"a child after the last write":   func(l *Lease) { l.Children[0].StartedAt = at(200_002 + startSkew + 1) },
		"a child before any was started": func(l *Lease) { l.Step = Created },
		"no child after one was started": func(l *Lease) { l.Children = nil },
	} {
		l := listed()
		change(&l)
		if l.Consistent("/root", 200_002) {
			t.Errorf("%s holds together", name)
		}
	}
}
