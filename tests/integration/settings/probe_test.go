//go:build darwin || linux

package settings_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	publicationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/publication"
	service "github.com/legrch/farol/apps/engine/modules/computer/app/services/settings"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
	probepeer "github.com/legrch/farol/apps/engine/modules/computer/infra/peers/probe"
	probesvc "github.com/legrch/farol/apps/engine/modules/task/app/services/probe"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	probect "github.com/legrch/farol/apps/engine/modules/task/inbound/peers/probe"
	proberpc "github.com/legrch/farol/apps/engine/modules/task/inbound/rpc/probe"
	"github.com/legrch/farol/apps/engine/modules/task/infra/clients/probe"
	taskv1 "github.com/legrch/farol/gen/task/v1"
	systemclock "github.com/legrch/farol/pkg/clock"
	"github.com/legrch/farol/pkg/envelope"
	"google.golang.org/protobuf/encoding/protojson"
)

// said answers every check with what was probed.
type said struct{ probed codex.Probed }

func (s said) Check(context.Context, probesvc.CheckQuery) (*probesvc.CheckResult, error) {
	return &probesvc.CheckResult{Probed: s.probed}, nil
}

// The engine's own check and the owner's come to the same measurement: the second
// goes to the desktop and comes back as the input of his command.
func TestBothWaysOfACheckAreTheSameMeasurement(t *testing.T) {
	proof := func(base, schema string) codex.Witness {
		return codex.Witness{BaseSchemaSHA256: strings.Repeat(base, 64), SchemaSHA256: strings.Repeat(schema, 64)}
	}
	for name, change := range map[string]func(*codex.Probed){
		"both proven":                 func(*codex.Probed) {},
		"a message it lacks":          func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.MessageLacking} },
		"a message nobody could read": func(p *codex.Probed) { p.Message = codex.Witness{Code: codex.SchemaUnsafe} },
		"no interrupt":                func(p *codex.Probed) { p.Interrupt = codex.Witness{Code: codex.InterruptLacking} },
		"no handoff": func(p *codex.Probed) {
			p.Handoff, p.Followup = codex.Witness{Code: codex.HandoffLacking}, codex.Witness{Code: codex.HandoffLacking}
			*p = p.Joined()
		},
	} {
		probed := codex.Probed{Path: "/x/codex", SHA256: strings.Repeat("a", 64), Version: "1.2.3", Protocol: codex.Protocol, SchemaSHA256: strings.Repeat("b", 64),
			Handoff: proof("b", "c"), Followup: proof("c", "d"), Message: proof("c", "e"), Interrupt: proof("c", "f")}
		change(&probed)
		own, _, err := probepeer.Codex{Task: probect.New(said{probed})}.Check(t.Context(), settings.Codex{ExecutablePath: probed.Path, ExecutableSHA256: probed.SHA256})
		must(t, err)

		answer, err := proberpc.New(said{probed}).Probe(t.Context(), &taskv1.CodexProbe{ExecutablePath: probed.Path})
		must(t, err)
		raw, err := protojson.Marshal(answer.Host)
		must(t, err)
		input, err := document.Decode(raw)
		must(t, err)
		host, _ := input.(*document.Object)
		stated, err := settings.ControlsOf(host)
		must(t, err)
		if stated == nil || !own.Controls.Same(stated) {
			t.Errorf("%s: by itself %+v, by the owner %+v", name, own.Controls, stated)
		}
		if own.ExecutablePath != host.Text("executablePath") || own.ExecutableSHA256 != host.Text("executableSha256") || own.Version != host.Text("version") ||
			own.Protocol != host.Text("protocol") || own.SchemaSHA256 != host.Text("schemaSha256") {
			t.Errorf("%s: %+v", name, own)
		}
	}
}

// carrying is the owner of the tasks as a publication asks it: it keeps what the
// last one said was measured.
type carrying struct {
	mu   sync.Mutex
	last *settings.Controls
}

func (c *carrying) Carry(_ context.Context, facts *peer.DocumentFacts, _ authority.Approval) (any, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.last = nil; facts != nil {
		c.last = facts.Controls
	}
	return nil, nil
}

func (c *carrying) carried() *settings.Controls {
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
--version) echo 'codex-cli 0.153.4' ;;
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
	client := probe.New(filepath.Join(directory, "scratch"))
	proven, err := client.Probe(t.Context(), codex.Selected{Path: path, SHA256: digest})
	must(t, err)
	must(t, os.Remove(filepath.Join(directory, "started")))
	c.choose(proven)
	before := string(document.Compact(c.saved()))

	// The next engine: another writer over the same file and publication.
	tasks, d := &carrying{}, &desktop{t: t}
	next := service.New(service.Dependencies{Documents: c.file, Held: c.file.Held(), Timers: systemclock.System{}, History: d, Tasks: d, Models: d,
		Delivery: true, WithTimeout: context.WithTimeout, NewID: func() string { return composedComputer }, Now: time.Now,
		Codex: probepeer.Codex{Task: probect.New(probesvc.New(probesvc.Dependencies{Probe: client}))}})
	answered(next.Initialize(t.Context(), service.InitializeCommand{}))
	answered(next.Attach(t.Context(), service.AttachCommand{Authority: publicationsvc.NewDocuments(publicationsvc.DocumentDependencies{Root: c.root,
		Gate: &sync.Mutex{}, Tasks: tasks, NewID: envelope.NewID, Now: time.Now})}))
	answered(next.Enable(t.Context(), service.EnableCommand{On: true}))
	published := answered(next.Publish(t.Context(), service.PublishCommand{}))
	if published.Status != service.Done || published.Served.Kind != peer.ServedGranted {
		t.Fatal(published.Code, published.Served.Kind)
	}
	waiting, done := context.WithTimeout(t.Context(), 20*time.Second)
	defer done()
	shown := answered(next.Next(waiting, service.NextQuery{After: published.Sequence}))
	carried := tasks.carried()
	if carried == nil || carried.ExecutableSHA256 != digest || carried.MessageLacking || carried.Message == nil || carried.Interrupt == nil ||
		carried.Message.SchemaSHA256 != proven.Message.SchemaSHA256 || carried.Interrupt.SchemaSHA256 != proven.Interrupt.SchemaSHA256 {
		t.Fatalf("carried %+v, shown %+v", carried, shown.Served)
	}
	// The one that was published serves on: it was told, not replaced.
	if shown.Served.Kind != peer.ServedGranted || published.Served.Publication == nil || shown.Served.Publication == nil ||
		shown.Served.Publication.PublishOperationID != published.Served.Publication.PublishOperationID {
		t.Fatalf("published anew: %+v then %+v", published.Served.Publication, shown.Served.Publication)
	}
	if after := string(document.Compact(c.saved())); after != before {
		t.Fatal("the check was saved: ", after)
	}
	answered(next.Publish(t.Context(), service.PublishCommand{}))
	answered(next.StopOwnWork(t.Context(), service.StopOwnWorkCommand{}))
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
		settings.RecordHost(settings.Host{ExecutablePath: proven.Path, ExecutableSHA256: proven.SHA256, Version: proven.Version, Protocol: proven.Protocol,
			SchemaSHA256: proven.SchemaSHA256, BuildID: composedBuild, TaskSource: evidence, SelectedPath: proven.Path}, "2026-12-28T09:00:00.000Z"),
		func(d *document.Object) (*document.Object, error) {
			return d.With("nativeHosts.taskRoute", route).With("revision", d.Count("revision")+1), nil
		},
	} {
		if made := answered(c.owner.Change(context.Background(), service.ChangeCommand{Edit: edit})); made.Status != service.Done {
			c.t.Fatal("the choice was not saved: ", made.Code)
		}
	}
}
