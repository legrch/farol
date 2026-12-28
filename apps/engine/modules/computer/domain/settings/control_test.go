package settings

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
)

func member(t *testing.T, raw string) *document.Object {
	t.Helper()
	value, err := document.Decode([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	read, _ := value.(*document.Object)
	return read
}

// A check that says nothing of the controls is no measurement, and one that proves
// neither is.
func TestControlsAreReadBesideTheCheckedFile(t *testing.T) {
	const witness = `{"kind":"k","protocol":"p","baseSchemaSha256":"b","schemaSha256":"s"}`
	proven := Control{Kind: "k", Protocol: "p", BaseSchemaSHA256: "b", SchemaSHA256: "s"}
	for name, row := range map[string]struct {
		input string
		want  *Controls
	}{
		"nothing said":   {`{"executableSha256":"x"}`, nil},
		"nothing proven": {`{"executableSha256":"x","taskControls":{}}`, &Controls{ExecutableSHA256: "x"}},
		"lacking":        {`{"executableSha256":"x","taskControls":{"messageLacking":true}}`, &Controls{ExecutableSHA256: "x", MessageLacking: true}},
		"both": {`{"executableSha256":"x","taskControls":{"message":` + witness + `,"interrupt":` + witness + `}}`,
			&Controls{ExecutableSHA256: "x", Message: &proven, Interrupt: &proven}},
	} {
		got, err := ControlsOf(member(t, row.input))
		if err != nil || !got.Same(row.want) {
			t.Errorf("%s: %+v %v", name, got, err)
		}
	}
	if _, err := ControlsOf(member(t, `{"taskControls":{"message":"odd"}}`)); err == nil {
		t.Error("an odd witness was read")
	}
}

func TestTwoMeasurementsAreTheSameOnlyInEveryPart(t *testing.T) {
	one := func() *Controls {
		return &Controls{ExecutableSHA256: "x", Message: &Control{Kind: "k"}, Interrupt: &Control{Kind: "k"}}
	}
	if !one().Same(one()) || !(*Controls)(nil).Same(nil) || one().Same(nil) || (*Controls)(nil).Same(&Controls{}) {
		t.Fatal("the same measurement")
	}
	for name, differ := range map[string]func(*Controls){
		"the file": func(c *Controls) { c.ExecutableSHA256 = "y" }, "the lack": func(c *Controls) { c.MessageLacking = true },
		"no message": func(c *Controls) { c.Message = nil }, "another interrupt": func(c *Controls) { c.Interrupt.SchemaSHA256 = "s" },
	} {
		other := one()
		if differ(other); one().Same(other) || other.Same(one()) {
			t.Error(name)
		}
	}
}

func savedCodex(t *testing.T, route, verification string) *document.Object {
	return member(t, `{"nativeHosts":{"taskRoute":`+route+`,"codex":{"executablePath":"/c","executableSha256":"x","version":"1","protocol":"p","schemaSha256":"s","localVerification":`+verification+`}}}`)
}

func TestTheChosenCodexNeedsARouteAndACheckThatStands(t *testing.T) {
	if got := ChosenCodex(savedCodex(t, `{}`, `{}`)); got == nil || *got != (Codex{ExecutablePath: "/c", ExecutableSHA256: "x"}) {
		t.Fatal(got)
	}
	if ChosenCodex(nil) != nil || ChosenCodex(savedCodex(t, `null`, `{}`)) != nil || ChosenCodex(savedCodex(t, `{}`, `null`)) != nil {
		t.Fatal("chosen without a route or a check")
	}
}

func TestARecheckIsOfTheVerySavedCodex(t *testing.T) {
	saved := savedCodex(t, `{}`, `{}`)
	check := func() Checked {
		return Checked{Codex: Codex{ExecutablePath: "/c", ExecutableSHA256: "x"}, Version: "1", Protocol: "p", SchemaSHA256: "s", Controls: Controls{ExecutableSHA256: "x"}}
	}
	if !Rechecks(saved, check()) {
		t.Fatal("the saved file")
	}
	for name, differ := range map[string]func(*Checked){
		"path": func(c *Checked) { c.ExecutablePath = "/d" }, "digest": func(c *Checked) { c.ExecutableSHA256 = "y" },
		"version": func(c *Checked) { c.Version = "2" }, "protocol": func(c *Checked) { c.Protocol = "q" },
		"schema": func(c *Checked) { c.SchemaSHA256 = "t" }, "controls' file": func(c *Checked) { c.Controls.ExecutableSHA256 = "y" },
	} {
		other := check()
		if differ(&other); Rechecks(saved, other) {
			t.Error("another", name)
		}
	}
	if Rechecks(member(t, `{}`), Checked{}) {
		t.Error("a check of nothing over nothing saved")
	}
}
