package command

import (
	"testing"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/identity"
)

func TestJobsAreTheFullCommandsOfTheConnection(t *testing.T) {
	h := newHarness(t)
	origin := h.d.Identity.Identity()
	for name, edit := range map[string]func(p *Attempt){
		"listed":    func(*Attempt) {},
		"workspace": func(p *Attempt) { p.full = false },
		"unstarted": func(p *Attempt) { p.handle = "" },
		"foreign":   func(p *Attempt) { p.execution.Origin.ConnectionID = "another" },
		"owner":     func(p *Attempt) { p.execution.Origin.OwnerID = "another" },
		"unknown":   func(p *Attempt) { p.cancelUnknown = true },
	} {
		p := staged{}.Attempt()
		p.full, p.handle, p.startedAt = true, "child", 7
		p.execution.Origin.ConnectionID, p.execution.Origin.OwnerID, p.execution.Origin.ComputerID = "configured", origin.OwnerID, origin.ComputerID
		p.execution.Origin.Host.ProfileID = origin.ProfileID
		p.execution.Origin.Host.Client = identity.ChatGPT
		edit(p)
		h.stage(name, p, true)
	}
	got := map[string]string{}
	for _, job := range h.capability().Jobs("configured") {
		got[job.OperationID] = string(job.State)
	}
	if len(got) != 2 || got["listed"] != "running" || got["unknown"] != "unknown" {
		t.Fatal(got)
	}
	if New(Deps{}).Jobs("configured") != nil {
		t.Fatal("jobs without a ledger")
	}
}
