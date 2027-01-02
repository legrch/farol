package proof

import (
	"errors"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	"github.com/legrch/farol/tests/support/documentfixture"
)

func digestOf(letter string) string { return strings.Repeat(letter, 64) }

// whole is a check of a Codex that proves everything.
func whole() Checked {
	control := func(kind string) *Control {
		return &Control{
			Kind:             kind,
			Protocol:         "codex-app-server/v2",
			BaseSchemaSHA256: digestOf("e"),
			SchemaSHA256:     digestOf("f"),
		}
	}
	return Checked{
		Codex: Codex{
			ExecutablePath:   "/x/codex",
			ExecutableSHA256: digestOf("a"),
		},
		Version:      "1.2.3",
		Protocol:     "codex-app-server/v2",
		SchemaSHA256: digestOf("b"),
		Handoff: Proof{
			BaseSchemaSHA256: digestOf("b"),
			SchemaSHA256:     digestOf("e"),
		},
		Followup: Proof{
			BaseSchemaSHA256: digestOf("e"),
			SchemaSHA256:     digestOf("d"),
		},
		Controls: Controls{
			ExecutableSHA256: digestOf("a"),
			Message:          control("codex-message-schema/v1"),
			Interrupt:        control("codex-interrupt-schema/v1"),
		},
	}
}

// The members and their order are those of the saved document.
func TestACheckIsSavedAsTheDesktopSavedIt(t *testing.T) {
	host, err := HostOf(whole(), digestOf("c"))
	if err != nil {
		t.Fatal(err)
	}
	file := `"executablePath":"/x/codex","executableSha256":"` + digestOf("a") + `","baseSchemaSha256":"` + digestOf("b") + `"`
	want := `{"handoff":{` + file + `,"status":"supported","contract":{"version":"1.2.3","protocol":"codex-app-server/v2","schemaSha256":"` + digestOf("e") +
		`","projectBoundCreateStatus":true}},"followup":{` + file + `,"status":"supported","contract":{"kind":"codex-followup-schema/v1","protocol":"codex-app-server/v2","baseSchemaSha256":"` +
		digestOf("e") + `","schemaSha256":"` + digestOf("d") + `"}}}`
	if got := string(document.Compact(host.TaskSource)); got != want {
		t.Fatalf("%s\n%s", got, want)
	}
	if host.ExecutablePath != "/x/codex" || host.ExecutableSHA256 != digestOf("a") || host.Version != "1.2.3" || host.Protocol != "codex-app-server/v2" ||
		host.SchemaSHA256 != digestOf("b") || host.BuildID != digestOf("c") || host.SelectedPath != "" || host.MissingPath != "" {
		t.Fatalf("%+v", host)
	}
	lacking := whole()
	lacking.Handoff, lacking.Followup = Proof{Code: "CODEX_HOST_HANDOFF_UNAVAILABLE"}, Proof{Code: "CODEX_HOST_HANDOFF_UNAVAILABLE"}
	lacking.Controls = Controls{ExecutableSHA256: digestOf("a")}
	host, err = HostOf(lacking, digestOf("c"))
	if err != nil {
		t.Fatal(err)
	}
	if got := string(document.Compact(host.TaskSource.At("handoff"))); got != `{`+file+`,"status":"unavailable","code":"CODEX_HOST_HANDOFF_UNAVAILABLE"}` {
		t.Fatal(got)
	}
}

// What a check does not say in one voice is not saved as a fact.
func TestACheckThatContradictsItselfIsNoHost(t *testing.T) {
	for name, change := range map[string]func(*Checked){
		"no digest":                       func(c *Checked) { c.ExecutableSHA256 = "x"; c.Controls.ExecutableSHA256 = "x" },
		"no version":                      func(c *Checked) { c.Version = "new" },
		"another protocol":                func(c *Checked) { c.Protocol = "p" },
		"a relative path":                 func(c *Checked) { c.ExecutablePath = "codex" },
		"a handoff over another schema":   func(c *Checked) { c.Handoff.BaseSchemaSHA256 = digestOf("0") },
		"a follow-up over another schema": func(c *Checked) { c.Followup.BaseSchemaSHA256 = digestOf("0") },
		"an unknown code":                 func(c *Checked) { c.Followup = Proof{Code: "ELSE"} },
		"controls of another file":        func(c *Checked) { c.Controls.ExecutableSHA256 = digestOf("0") },
		"a message of another kind":       func(c *Checked) { c.Controls.Message.Kind = "codex-interrupt-schema/v1" },
		"a message over another schema":   func(c *Checked) { c.Controls.Message.BaseSchemaSHA256 = digestOf("0") },
		"an interrupt of another kind":    func(c *Checked) { c.Controls.Interrupt.Kind = "k" },
		"an interrupt without a digest":   func(c *Checked) { c.Controls.Interrupt.SchemaSHA256 = "" },
		"a message proven and lacking":    func(c *Checked) { c.Controls.MessageLacking = true },
		"a control without a handoff": func(c *Checked) {
			c.Handoff, c.Followup = Proof{Code: "CODEX_HOST_HANDOFF_UNAVAILABLE"}, Proof{Code: "CODEX_HOST_HANDOFF_UNAVAILABLE"}
		},
	} {
		odd := whole()
		if change(&odd); odd.Version == "" {
			t.Fatal(name)
		}
		if host, err := HostOf(odd, digestOf("c")); err == nil {
			t.Errorf("%s: %+v", name, host)
		}
	}
	if _, err := HostOf(whole(), "development"); err == nil {
		t.Error("a build without a digest")
	}
}

func TestAFailureIsRecordedAsItsKind(t *testing.T) {
	held := documentfixture.Rich(t)
	for _, row := range []struct {
		err         error
		code        domain.CodexCode
		unsupported bool
	}{
		{&domain.CodexFailure{
			Code:    domain.CodexIncompatible,
			Version: "1.2.3",
		}, domain.CodexIncompatible, true},
		{&domain.CodexFailure{Code: domain.CodexUnsafe}, domain.CodexUnsafe, false},
		{errors.New("/a/path"), domain.CodexFailed, false},
	} {
		failed := FailureOf(row.err)
		if failed.Code != row.code || failed.Error() != string(row.code) {
			t.Error(failed)
		}
		kind, version := "unreachable", ""
		if row.unsupported {
			kind, version = "unsupported", failed.Version
		}
		got, want := documentfixture.Made(t, RecordedOf(failed), held), documentfixture.Made(t, settings.HostFailed(kind, version), held)
		if string(document.Compact(got)) != string(document.Compact(want)) {
			t.Error(row.code, string(document.Compact(got)))
		}
	}
}

func TestACheckOfTheSavedCodexIsNoneOfAnother(t *testing.T) {
	d := savedCodex(t, `{}`, `{}`).With("nativeHosts.generation", 2.0)
	saved := SavedCodexOf(d)
	if saved != (SavedCodex{
		Path:       "/c",
		Generation: 2,
	}) || SavedCodexOf(nil) != (SavedCodex{}) {
		t.Fatal(saved)
	}
	same := func(d *document.Object) (*document.Object, error) { return d, nil }
	keep := StillOf(&saved, same)
	for _, other := range []settings.Change{keep, StillOf(nil, same), WhileOf(&saved, same)} {
		if next, err := other(d); err != nil || next != d {
			t.Fatal(err)
		}
	}
	for name, other := range map[string]*document.Object{
		"another path":       d.With("nativeHosts.codex.executablePath", "/d"),
		"a later choice":     d.With("nativeHosts.generation", 3.0),
		"the same one again": d.With("nativeHosts.codex.verifiedAt", "2030-01-01T00:00:00.000Z"),
		"none":               d.With("nativeHosts.codex", nil),
	} {
		if _, err := keep(other); !errors.Is(err, domain.ErrAuthorityMoved) {
			t.Error(name, err)
		}
	}
}
