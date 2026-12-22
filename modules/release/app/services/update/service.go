package update

import (
	"context"
	"github.com/legrch/farol/modules/release/app/ports/client"
	release "github.com/legrch/farol/modules/release/domain"
	updaterdomain "github.com/legrch/farol/modules/release/domain/updater"
)

// Service owns one updater lifetime. Ports own effects; snapshots do not grant
// filesystem, provider, browser, or install authority. No background timer runs.
type Service struct {
	mu        release.StateGate
	state     release.State
	runtime   client.Runtime
	clock     client.Clock
	drained   chan struct{}
	cancelled chan struct{}
}

func New(runtime client.Runtime, clock client.Clock, gate release.StateGate) *Service {
	drained := make(chan struct{})
	close(drained)
	return &Service{mu: gate, runtime: runtime, clock: clock, drained: drained, cancelled: make(chan struct{})}
}

type StatusQuery struct{}
type StatusResult struct{ View View }
type View struct {
	Phase            string
	CheckedAt        *int64
	Version          string
	Deferred         bool
	BlockedBy        string
	Code             string
	RecoveryRequired bool
	RollbackVersion  string
}

func (s *Service) Status(context.Context, StatusQuery) (*StatusResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return &StatusResult{View: view(s.state.Snapshot())}, nil
}

func (s *Service) begin(start func() bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !start() {
		return false
	}
	s.drained = make(chan struct{})
	return true
}

func (s *Service) finish(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
	close(s.drained)
}

// classified keeps the code of the first refusal. Only an error that is that
// refusal, alone or in single wrappers, may lower the caller's default. Beside
// anything else, a second clean refusal included, the default holds and any
// refusal may still raise it. A cause that reports an unknown outcome itself,
// or a graph too large to read, requires recovery whatever the default.
func classified(err error, code string, uncertain bool) release.Failure {
	var first *release.Refusal
	found, sole, held, unsure := false, true, false, false
	complete := updaterdomain.Walk(err, func(e error) bool {
		unknown, _ := updaterdomain.Verdict(e)
		unsure = unsure || unknown
		switch f := e.(type) {
		case *release.Refusal:
			if !found {
				found, first = true, f
			}
			held = held || f != nil && f.RecoveryRequired != nil && *f.RecoveryRequired
		case interface{ Unwrap() []error }:
			sole = false
		}
		return true
	})
	required := uncertain || held || unsure || !complete
	if first != nil && validCode(first.Code) {
		code = first.Code
		if complete && !unsure && sole && first.RecoveryRequired != nil {
			required = *first.RecoveryRequired
		}
	}
	return release.Failure{Code: code, RecoveryRequired: required}
}

func archive(a client.Archive) release.Archive {
	return release.Archive{Handle: a.Handle, Version: a.Version, BuildID: a.BuildID, SHA256: a.SHA256}
}
func archivePort(a release.Archive) client.Archive {
	return client.Archive{Handle: a.Handle, Version: a.Version, BuildID: a.BuildID, SHA256: a.SHA256}
}

func validArchive(a *client.Archive) bool {
	if a == nil || a.Handle == "" || len(a.Handle) > 4096 || a.Version == "" || len(a.Version) > 128 {
		return false
	}
	for _, d := range []string{a.BuildID, a.SHA256} {
		if len(d) != 64 {
			return false
		}
		for _, c := range d {
			if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
				return false
			}
		}
	}
	return true
}

func view(v release.Snapshot) View {
	phases := [...]string{"idle", "checking", "downloading", "ready", "applying", "recovery", "failed"}
	return View{Phase: phases[v.Phase], CheckedAt: v.CheckedAt, Version: v.Version, Deferred: v.Deferred, BlockedBy: v.BlockedBy, Code: v.Code, RecoveryRequired: v.RecoveryRequired, RollbackVersion: v.RollbackVersion}
}

func validCode(code string) bool {
	if len(code) == 0 || len(code) > 101 || code[0] < 'A' || code[0] > 'Z' {
		return false
	}
	for _, c := range code {
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_') {
			return false
		}
	}
	return true
}
