package host

import (
	"context"
	"strings"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	app "github.com/legrch/farol/apps/engine/modules/computer/app/services/host"
)

// told is the image owner that notes what it was asked to recheck.
type told struct{ image capability.Image }

func (i *told) Recheck(_ context.Context, asked capability.Image) error {
	i.image = asked
	return nil
}

func TestThePushNamesTheDigestOfAPinnedCopy(t *testing.T) {
	seen := &told{}
	owner := app.New(app.Dependencies{Image: seen})
	s := &served{t: t, owner: owner, methods: methodsOf(t, owner)}
	digest := strings.Repeat("a", 64)
	push := func(counter, digest string) string {
		return `{"counter":"` + counter + `",` + quiet + `,"resources":{"executable":"/copy/run","directory":"/copy/code","pinned":true` + digest + `}}`
	}
	s.ok("computer.desktop.facts", push("1", `,"digest":"`+digest+`"`), `{"applied":true}`)
	if _, err := owner.Resources(context.Background(), app.ResourcesQuery{}); err != nil ||
		seen.image != (capability.Image{Directory: "/copy/code", Executable: "/copy/run", Digest: digest}) {
		t.Fatal(seen.image, err)
	}
	// One that is not told reaches the owner of the image as such, which refuses it.
	s.ok("computer.desktop.facts", push("2", ""), `{"applied":true}`)
	if _, err := owner.Resources(context.Background(), app.ResourcesQuery{}); err != nil || seen.image.Digest != "" {
		t.Fatal(seen.image, err)
	}
	if got := s.call("computer.desktop.facts", push("3", `,"digest":"short"`)); got.Status == "ok" {
		t.Fatal("no digest")
	}
}

// Every field of a push reaches the owner of the facts.
func TestThePushCarriesEveryFact(t *testing.T) {
	s := serve(t)
	s.ok("computer.desktop.facts", `{"counter":"18446744073709551615","quit":false,"update":false,"agent":true,"configuring":true,"fresh":true,`+
		`"resources":{"executable":"/run","directory":"/code","pinned":false,"home":"/home","temp":"/temp",`+
		`"client":{"path":"/client","sha256":"`+strings.Repeat("b", 64)+`"},"runtime":"installed"}}`, `{"applied":true}`)
	held, err := s.owner.Facts(context.Background(), app.FactsQuery{})
	if err != nil || !held.Agent || !held.Configuring || !held.Fresh || held.Told == nil {
		t.Fatalf("%+v %v", held, err)
	}
	told := *held.Told
	if told.Executable != "/run" || told.Directory != "/code" || told.Home != "/home" || told.Temp != "/temp" || told.Runtime != "installed" ||
		told.Client == nil || told.Client.Path != "/client" || told.Client.SHA256 != strings.Repeat("b", 64) {
		t.Fatalf("%+v", told)
	}
}
