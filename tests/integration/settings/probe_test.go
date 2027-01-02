//go:build darwin || linux

package settings_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	documentcap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/document"
	settingscap "github.com/legrch/farol/apps/engine/modules/computer/app/capabilities/settings"
	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/proof"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	connectorrpc "github.com/legrch/farol/apps/engine/modules/computer/inbound/rpc/connector"
	computerprobepeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/probe"
	clientport "github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	taskprobepeer "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
	probeclient "github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/tests/support/settingsfixture"
)

// carrying is the owner of the tasks as a publication asks it: it keeps what the
// last one said was measured.
type carrying struct {
	mu   sync.Mutex
	last *proof.Controls
}

func (c *carrying) Carry(_ context.Context, params peerport.CarryParams) (any, error) {
	facts := params.Facts

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last = nil; facts != nil {
		c.last = facts.Controls
	}
	return nil, nil
}

func (c *carrying) carried() *proof.Controls {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.last
}

// stand is a Codex that is a script beside a generated schema. Nothing here is
// evidence of a real one.
func stand(t *testing.T, directory string) (path, digest string) {
	t.Helper()
	raw, err := os.ReadFile("../../../apps/engine/modules/task/infra/clients/probe/testdata/schema.json")
	must(t, err)
	var schema map[string]json.RawMessage
	must(t, json.Unmarshal(raw, &schema))
	for name, text := range schema {
		file := filepath.Join(directory, "schema", name)
		must(t, os.MkdirAll(filepath.Dir(file), 0o700))
		must(t, os.WriteFile(file, text, 0o600))
	}
	script := `#!/bin/sh
echo "$1" >> '` + directory + `/started'
case "$*" in
--version) echo 'codex-cli 0.180.0' ;;
"app-server generate-json-schema --experimental --out "*) cp -R '` + directory + `/schema' "$5" ;;
*) exit 64 ;;
esac
`
	path = filepath.Join(directory, "codex")
	// No child that is being started may hold it open for writing.
	syscall.ForkLock.RLock()
	err = os.WriteFile(path, []byte(script), 0o700)
	syscall.ForkLock.RUnlock()
	must(t, err)
	sum := sha256.Sum256([]byte(script))
	return path, hex.EncodeToString(sum[:])
}

// The next engine over saved settings with a chosen Codex publishes, and no more is
// asked of it: the publication in force then carries what that Codex proves, and
// nothing was saved for it.
func TestAPublicationCarriesTheProofsNobodyAskedFor(t *testing.T) {
	c := compose(t)
	directory := filepath.Join(c.base, "codex")
	must(t, mkdir(directory))
	path, digest := stand(t, directory)
	client := probeclient.New(filepath.Join(directory, "scratch"))
	proven, err := client.Pick(t.Context(), clientport.PickParams{
		Name: path,
		Expected: &codex.Expected{
			Path:   path,
			SHA256: digest,
		},
	})
	must(t, err)
	must(t, os.Remove(filepath.Join(directory, "started")))
	c.choose(proven)
	before := string(document.Compact(c.saved()))

	// The next engine: another writer over the same file and publication.
	tasks, d := &carrying{}, &desktop{t: t}
	next := settingscap.New(settingsfixture.Complete(settingscap.Deps{
		BuildID:   "build",
		Documents: c.file,
		Held:      c.file.Held(),
		Timers:    systemclock.System{},
		History:   d,
		Tasks:     d,
		Delivery:  true,
		Deadlines: systemclock.System{},
		IDs:       fixtureIDs(func() string { return composedComputer }),
		Now:       time.Now,
		Codex:     computerprobepeer.Client{Task: taskprobepeer.New(probesvc.New(probesvc.Deps{Probe: client}))},
	}))
	next.Initialize(t.Context(), false)
	next.Attach(documentcap.New(documentcap.Deps{
		Root:      c.root,
		Gate:      &sync.Mutex{},
		Tasks:     tasks,
		Published: unheard{},
		IDs:       connectorrpc.IDs{},
		Now:       time.Now,
	}))
	next.Enable(t.Context(), true)
	published := next.Publish(t.Context(), settingscap.Left{})
	if published.Status != settingscap.Done || published.Served.Kind != settings.ServedGranted {
		t.Fatal(published.Code, published.Served.Kind)
	}
	waiting, done := context.WithTimeout(t.Context(), 20*time.Second)
	defer done()
	shown := next.Next(waiting, published.Sequence, false)
	carried := tasks.carried()
	if carried == nil || carried.ExecutableSHA256 != digest || carried.MessageLacking || carried.Message == nil || carried.Interrupt == nil ||
		carried.Message.SchemaSHA256 != proven.Message.SchemaSHA256 || carried.Interrupt.SchemaSHA256 != proven.Interrupt.SchemaSHA256 {
		t.Fatalf("carried %+v, shown %+v", carried, shown.Served)
	}
	// The one that was published serves on: it was told, not replaced.
	if shown.Served.Kind != settings.ServedGranted || published.Served.Publication == nil || shown.Served.Publication == nil ||
		shown.Served.Publication.PublishOperationID != published.Served.Publication.PublishOperationID {
		t.Fatalf("published anew: %+v then %+v", published.Served.Publication, shown.Served.Publication)
	}
	if after := string(document.Compact(c.saved())); after != before {
		t.Fatal("the check was saved: ", after)
	}
	next.Publish(t.Context(), settingscap.Left{})
	must(t, next.StopOwnWork(t.Context()))
	if ran, err := os.ReadFile(filepath.Join(directory, "started")); err != nil || string(ran) != "--version\napp-server\n" {
		t.Fatal("ran ", string(ran), err)
	}
}

// choose saves that Codex as the owner's choice, with a task route over it.
func (c *composed) choose(proven codex.Probed) {
	c.t.Helper()
	of := func(contract string) string {
		return `{"executablePath":"` + proven.Path + `","executableSha256":"` + proven.SHA256 + `","baseSchemaSha256":"` + proven.SchemaSHA256 +
			`","status":"supported","contract":` + contract + `}`
	}
	decoded := func(raw string) *document.Object {
		value, err := document.Decode([]byte(raw))
		must(c.t, err)
		made, _ := value.(*document.Object)
		return made
	}
	evidence := decoded(`{"handoff":` + of(`{"version":"`+proven.Version+`","protocol":"`+proven.Protocol+`","schemaSha256":"`+proven.Handoff.SchemaSHA256+`","projectBoundCreateStatus":true}`) +
		`,"followup":` + of(`{"kind":"`+codex.FollowupKind+`","protocol":"`+proven.Protocol+`","baseSchemaSha256":"`+proven.Handoff.SchemaSHA256+`","schemaSha256":"`+proven.Followup.SchemaSHA256+`"}`) + `}`)
	route := decoded(`{"transport":"codex-shared-proxy/v1","socketPath":"/opt/codex.sock","expectedCodexHome":"/opt/home","workspaceId":"` + composedFolder +
		`","projectId":"00000000-0000-4000-8000-000000000001","projectRoot":"/a","projectIdentity":{"device":"1","inode":"2"},"gitCommonDirectory":"/a/.git",
		"execution":{"sandbox":"read-only","approvalPolicy":"on-request"},"harness":"codex","computerGeneration":1,"hostGeneration":1,
		"approvedAt":"2026-10-04T09:00:00.000Z","expiresAt":1791104400000}`)
	for _, edit := range []settings.Change{
		settings.RecordHost(settings.Host{
			ExecutablePath:   proven.Path,
			ExecutableSHA256: proven.SHA256,
			Version:          proven.Version,
			Protocol:         proven.Protocol,
			SchemaSHA256:     proven.SchemaSHA256,
			BuildID:          composedBuild,
			TaskSource:       evidence,
			SelectedPath:     proven.Path,
		}, "2026-12-28T09:00:00.000Z"),
		func(d *document.Object) (*document.Object, error) {
			return d.With("nativeHosts.taskRoute", route).With("revision", d.Count("revision")+1), nil
		},
	} {
		if made := c.owner.Change(context.Background(), request.Change{Edit: edit}); made.Status != settingscap.Done {
			c.t.Fatal("the choice was not saved: ", made.Code)
		}
	}
}
