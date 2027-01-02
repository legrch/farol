package settings

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	peerport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/audit"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/request"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// found is a check of the Codex at path as overARoute saves it, which proves
// neither control.
func found(path, digest string) settings.Checked {
	return settings.Checked{
		Codex: settings.Codex{
			ExecutablePath:   path,
			ExecutableSHA256: digest,
		},
		Version:      "1.2.3",
		Protocol:     "codex-app-server/v2",
		SchemaSHA256: strings.Repeat("b", 64),
		Controls:     settings.Controls{ExecutableSHA256: digest},
	}
}

// program is the check: it answers once it is let go, or gives up with its caller.
type program struct {
	answer  settings.Checked
	refused *settings.SchemaRefusal
	fails   error
	let     chan struct{}
	runs    atomic.Int32
	ended   atomic.Bool
	asked   settings.CodexPick
	bounded bool
}

func (p *program) Check(ctx context.Context, pick settings.CodexPick) (*peerport.CheckResult, error) {
	p.runs.Add(1)
	defer p.ended.Store(true)
	p.asked = pick
	_, p.bounded = ctx.Deadline()
	select {
	case <-p.let:
		return &peerport.CheckResult{
			Found:   p.answer,
			Refused: p.refused,
		}, p.fails
	case <-ctx.Done():
		return &peerport.CheckResult{
			Found:   settings.Checked{},
			Refused: p.refused,
		}, ctx.Err()
	}
}

// refusalRows keeps the rows that were asked for.
type refusalRows struct {
	told []audit.Own
}

func (r *refusalRows) Write(_ context.Context, own audit.Own) { r.told = append(r.told, own) }

// rowOf is the row of a refusal after a check that took so long.
func rowOf(refusal settings.SchemaRefusal, took time.Duration) audit.Own {
	return audit.CodexRefusal(refusal.Proof, refusal.Code, took)
}

// probes is a owner of a launch that may control tasks, over saved, with a check
// that hangs until it is let go. It runs inside a synctest bubble.
func probes(t *testing.T, saved *document.Object) (*Capability, *world, *program) {
	t.Helper()
	s, w := open(t, saved)
	enable(t, s)
	p := &program{
		answer: found("/x/codex", chosenDigest),
		let:    make(chan struct{}),
	}
	s.deps.Codex, s.deps.Now = p, time.Now
	return s, w, p
}

func publishes(t *testing.T, s *Capability) Outcome {
	t.Helper()
	result := s.Publish(t.Context(), Left{})
	return result.Outcome
}

func sequence(t *testing.T, s *Capability) uint64 {
	t.Helper()
	shown := s.Snapshot(t.Context())
	return shown.Sequence
}

// The publication answers while the program hangs. What that finds then amends the
// publication in force and is shown; nothing is saved or withdrawn for it.
func TestAPublicationHasTheChosenCodexCheckedBesideIt(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p := probes(t, overARoute(t))
		s.deps.Reservation = booking{publish: func(context.Context) (func(), string) { return func() {}, "" }}
		published := publishes(t, s)
		outcome(t, published, Done, "")
		synctest.Wait()
		if w.order() != "withdraw publish" || p.runs.Load() != 1 || p.ended.Load() || provenOf(t, s) != nil {
			t.Fatal("not beside the publication", p.runs.Load())
		}
		if p.asked.Path != "/x/codex" || *p.asked.Expected != (settings.Codex{
			ExecutablePath:   "/x/codex",
			ExecutableSHA256: chosenDigest,
		}) || !p.bounded {
			t.Fatal("asked", p.asked, p.bounded)
		}
		s.deps.Reservation = booking{publish: func(context.Context) (func(), string) {
			t.Error("the authority was taken for a check")
			return nil, "AUTHORITY_CHANGE_IN_PROGRESS"
		}}
		file := w.file
		close(p.let)
		synctest.Wait()
		if w.order() != "amend" || w.carried == nil || w.carried.ExecutableSHA256 != chosenDigest || s.behind() || w.file != file || sequence(t, s) <= published.Sequence {
			t.Fatal("not taken", w.carried)
		}
	})
}

// Whatever becomes of it, a second publication runs no second program.
func TestTheChosenCodexIsCheckedOncePerEngine(t *testing.T) {
	for name, change := range map[string]func(*program){
		"proven":       func(*program) {},
		"failed":       func(p *program) { p.fails = errPort },
		"another file": func(p *program) { p.answer = found("/x/codex", otherDigest) },
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _, p := probes(t, overARoute(t))
				change(p)
				publishes(t, s)
				publishes(t, s)
				synctest.Wait()
				close(p.let)
				synctest.Wait()
				before := sequence(t, s)
				s.measured.held = nil
				s.startProbe(t.Context())
				synctest.Wait()
				if p.runs.Load() != 1 || sequence(t, s) != before {
					t.Fatal("ran", p.runs.Load())
				}
			})
		})
	}
}

// A publication that is refused has it checked too, and one that finds nothing to
// check leaves that to the next.
func TestALookThatFindsNothingLeavesTheCheckToTheNextPublication(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p := probes(t, chosenCodex(t))
		close(p.let)
		publishes(t, s)
		synctest.Wait()
		if p.runs.Load() != 0 {
			t.Fatal("checked without a route")
		}
		w.on = nil
		// Install a saved route before the next publication.
		outcome(t, change(t, s, request.Change{Edit: func(d *document.Object) (*document.Object, error) {
			return d.With("nativeHosts.taskRoute", route(t, "1")), nil
		}}), Done, "")
		s.deps.Reservation = booking{publish: func(context.Context) (func(), string) { return nil, codeAuthority }}
		if got := publishes(t, s); got.Status != Refused {
			t.Fatal(got.Status)
		}
		synctest.Wait()
		if p.runs.Load() != 1 || provenOf(t, s) == nil {
			t.Fatal("ran", p.runs.Load())
		}
	})
}

// What is owed is read from a disk, so it is asked beside the call.
func TestAPublicationWaitsForNoLookAtTheJournal(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _ := open(t, overARoute(t))
		p := &program{let: make(chan struct{})}
		s.deps.Codex = p
		reading := make(chan struct{})
		owe(s, func() bool { <-reading; return false })
		outcome(t, publishes(t, s), Done, "")
		synctest.Wait()
		close(reading)
		synctest.Wait()
		if p.runs.Load() != 0 {
			t.Fatal("checked although nothing is owed")
		}
	})
}

// Keep the route and invalidate just the executable digest while the
// launch probe is pending. A successful owner check would also install controls.
func replaceDigest(t *testing.T, s *Capability) {
	t.Helper()
	outcome(t, change(t, s, request.Change{
		Host: true,
		Edit: func(d *document.Object) (*document.Object, error) {
			return d.With("nativeHosts.codex.executableSha256", otherDigest).With("revision", d.Count("revision")+1), nil
		},
	}), Done, "")
}

// The look at the journal may last. Only what is chosen when it answers may run, and
// a Codex that the owner had measured meanwhile needs no run.
func TestTheCheckRunsOnlyWhatIsChosenWhenItBegins(t *testing.T) {
	for name, now := range map[string]struct {
		meanwhile func(*testing.T, *Capability)
		runs      string
	}{
		"nothing changed": {func(*testing.T, *Capability) {}, chosenDigest},
		"cleared":         {func(t *testing.T, s *Capability) { outcome(t, change(t, s, clearCodex), Done, "") }, ""},
		"another file":    {replaceDigest, otherDigest},
		"his own check":   {func(t *testing.T, s *Capability) { s.beside(measuredOf(chosenDigest, true))() }, ""},
		"unread":          {func(_ *testing.T, s *Capability) { s.unread = true }, ""},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _ := open(t, overARoute(t))
				p := &program{
					fails: errPort,
					let:   make(chan struct{}),
				}
				close(p.let)
				s.deps.Codex, s.deps.Now = p, time.Now
				reading := make(chan struct{})
				owe(s, func() bool { <-reading; return true })
				publishes(t, s)
				synctest.Wait()
				now.meanwhile(t, s)
				close(reading)
				synctest.Wait()
				ran := ""
				if p.asked.Expected != nil {
					ran = p.asked.Expected.ExecutableSHA256
				}
				if ran != now.runs || s.probing.begun != (now.runs != "") {
					t.Fatal("ran", p.asked, s.probing.begun)
				}
			})
		})
	}
}

// What the owner did while the program ran outranks it: his own check stands, and a
// document that chose another file, or none, takes nothing.
func TestWhatTheOwnerDidMeanwhileStands(t *testing.T) {
	for name, meanwhile := range map[string]func(*testing.T, *Capability){
		"his own check": func(t *testing.T, s *Capability) {
			s.beside(measuredOf(chosenDigest, true))()
		},
		"another file": replaceDigest,
		"no file": func(t *testing.T, s *Capability) {
			if made := change(t, s, clearCodex); made.Status != Done {
				t.Fatal(made.Status, made.Code)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, w, p := probes(t, overARoute(t))
				publishes(t, s)
				synctest.Wait()
				meanwhile(t, s)
				held, before := provenOf(t, s), sequence(t, s)
				w.order()
				close(p.let)
				synctest.Wait()
				if !p.ended.Load() || provenOf(t, s) != held || w.order() != "" || sequence(t, s) != before {
					t.Fatalf("held %+v", provenOf(t, s))
				}
			})
		})
	}
}

func TestTheCheckPublishesOnce(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, w, p := probes(t, overARoute(t))
		publishes(t, s)
		synctest.Wait()
		close(p.let)
		synctest.Wait()
		if taken := provenOf(t, s) != nil; !taken || w.order() == "" {
			t.Fatal("publication", taken)
		}
		publishes(t, s)
		synctest.Wait()
		if p.runs.Load() != 1 {
			t.Fatal("tried again")
		}
	})
}

// The refused proof is told with the time the check took, whether anything was
// found beside it or not. A check that refused no proof tells nothing.
func TestARefusedProofIsToldOnce(t *testing.T) {
	lacks := &settings.SchemaRefusal{
		Proof: "message",
		Code:  "CODEX_HOST_MESSAGE_UNAVAILABLE",
	}
	for name, row := range map[string]struct {
		refused *settings.SchemaRefusal
		fails   error
	}{
		"beside what was found": {lacks, nil},
		"alone":                 {lacks, errPort},
		"none":                  {nil, nil},
		"failed":                {nil, errPort},
	} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				s, _, p := probes(t, overARoute(t))
				rows := &refusalRows{}
				p.refused, p.fails, s.deps.Refusals = row.refused, row.fails, rows
				publishes(t, s)
				time.Sleep(3 * time.Second)
				close(p.let)
				synctest.Wait()
				if want := map[bool]int{true: 1}[row.refused != nil]; len(rows.told) != want || want == 1 && rows.told[0] != rowOf(*lacks, 3*time.Second) {
					t.Fatal(rows.told)
				}
				if (provenOf(t, s) != nil) != (row.fails == nil) {
					t.Fatal("held", provenOf(t, s))
				}
			})
		})
	}
}

// A program that never answers is given up by the check itself.
func TestTheCheckHasALimitOfItsOwn(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s, _, p := probes(t, overARoute(t))
		publishes(t, s)
		time.Sleep(probeLimit)
		synctest.Wait()
		if !p.ended.Load() || provenOf(t, s) != nil {
			t.Fatal("still runs")
		}
	})
}

// A check nobody asked for is taken only of the chosen path and file, and never in
// the place of one already held. Nothing is written or withdrawn for it: the
// publication in force is told where one carries it, and no authority is asked.
func TestOnlyACheckOfTheVeryChosenCodexIsTaken(t *testing.T) {
	good := found("/x/codex", chosenDigest)
	s, w := open(t, overARoute(t))
	s.deps.Reservation = booking{publish: func(context.Context) (func(), string) {
		t.Error("the authority was taken for a measurement")
		return nil, ""
	}}
	enable(t, s)
	before := s.Snapshot(t.Context())
	for name, differ := range map[string]func(*settings.Checked){
		"another path":     func(c *settings.Checked) { c.ExecutablePath = "/y/codex" },
		"another digest":   func(c *settings.Checked) { *c = found("/x/codex", otherDigest) },
		"another version":  func(c *settings.Checked) { c.Version = "1.2.4" },
		"another protocol": func(c *settings.Checked) { c.Protocol = "codex-app-server/v3" },
		"another schema":   func(c *settings.Checked) { c.SchemaSHA256 = otherDigest },
		"other controls":   func(c *settings.Checked) { c.Controls.ExecutableSHA256 = otherDigest },
		"nothing":          func(c *settings.Checked) { *c = settings.Checked{} },
	} {
		other := good
		differ(&other)
		if s.remeasure(t.Context(), other); sequence(t, s) != before.Sequence || provenOf(t, s) != nil || w.order() != "" {
			t.Fatalf("%s: held %+v", name, provenOf(t, s))
		}
	}
	// Told to nobody, it waits for the next publication.
	w.gone = true
	s.remeasure(t.Context(), good)
	if sequence(t, s) <= before.Sequence || w.order() != "amend" || !s.behind() || w.carried == nil || !document.Same(w.published, before.Document) {
		t.Fatal("not taken")
	}
	first, shown := provenOf(t, s), sequence(t, s)
	if s.remeasure(t.Context(), good); provenOf(t, s) != first || w.order() != "" || sequence(t, s) != shown {
		t.Fatal("replaced what was held")
	}
	w.gone = false
	if _ = s.Ask(t.Context(), launch("computer")); w.order() != "save amend" || s.behind() {
		t.Fatal("not told with the next write")
	}
}

// A check that no publication is to carry, or that cannot be told, is held and
// shown, and withdraws nothing.
func TestACheckIsToldOnlyWherePublicationsCarryIt(t *testing.T) {
	good := found("/x/codex", chosenDigest)
	s, w := open(t, overARoute(t))
	owe(s, func() bool { return true })
	before := sequence(t, s)
	if s.remeasure(t.Context(), good); sequence(t, s) <= before || w.order() != "" || provenOf(t, s) == nil {
		t.Fatal("held for no publication")
	}
	s, w = open(t, overARoute(t))
	enable(t, s)
	w.amend = errPort
	before = sequence(t, s)
	if s.remeasure(t.Context(), good); w.order() != "amend" || !s.behind() || provenOf(t, s) == nil || sequence(t, s) <= before {
		t.Fatal("counted as carried, or not shown")
	}
}

// A document that was never read back is read first, and one that cannot be read
// takes nothing.
func TestACheckIsTakenOverTheFileAsItIs(t *testing.T) {
	for _, failures := range []int{0, 1} {
		s, w := open(t, overARoute(t))
		enable(t, s)
		s.unread, w.loads = true, failures
		if s.remeasure(t.Context(), found("/x/codex", chosenDigest)); (provenOf(t, s) != nil) != (failures == 0) || s.unread != (failures != 0) {
			t.Fatal(failures, provenOf(t, s))
		}
	}
}
