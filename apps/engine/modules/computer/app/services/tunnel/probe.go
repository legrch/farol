package tunnel

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	capabilityport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"
)

// ProbeTunnelCommand picks a file on a host for the choice of a new client.
type ProbeTunnelCommand struct {
	Host      tunnel.Host
	Selection tunnel.Selection
}

// ProbeTunnelResult is the number of the job, whose end Observe hands on, or the code
// that refused it.
type ProbeTunnelResult struct {
	Refused string
	Job     uint64
}

// ProbeTunnel asks a file for its version, for the choice of a new client. The choice is
// judged before the file is run and again after it. A refused one binds the
// backend to no host.
func (s *Service) ProbeTunnel(ctx context.Context, cmd ProbeTunnelCommand) (*ProbeTunnelResult, error) {
	if code := s.deps.Tunnel.Fits(cmd.Host); code != "" {
		return &ProbeTunnelResult{Refused: code}, nil
	}
	judge := s.deps.Tunnel.Judged()
	if code := chosen(ctx, judge, false); code != "" {
		return &ProbeTunnelResult{Refused: code}, nil
	}
	used := s.deps.Tunnel.Use(cmd.Host)
	if used.Code != "" {
		return &ProbeTunnelResult{Refused: used.Code}, nil
	}
	return s.job(func(ctx context.Context) Done {
		probed, err := used.Tunnel.Probe(ctx, cmd.Selection)
		if err != nil {
			return ended(err)
		}
		if code := chosen(ctx, judge, true); code != "" {
			return ended(failure.New(failure.Refused, code))
		}
		done := ended(nil)
		done.Probed = *probed
		return done
	}), nil
}

// job runs one longer call. Its result goes through the queue under the number
// answered now.
func (s *Service) job(run func(context.Context) Done) *ProbeTunnelResult {
	s.mutex.Lock()
	if s.deps.Tunnel.Shut() {
		s.mutex.Unlock()
		return &ProbeTunnelResult{Refused: tunnel.CodeWithdrawn}
	}
	s.number++
	number := s.number
	s.jobs++
	s.mutex.Unlock()
	go func() {
		defer s.leave()
		done := run(s.stop)
		done.Job = number
		s.queue.push(item{done: &done})
	}()
	return &ProbeTunnelResult{Job: number}
}

// leave ends one job.
func (s *Service) leave() {
	s.mutex.Lock()
	defer s.mutex.Unlock()
	if s.jobs--; s.jobs == 0 && s.idle != nil {
		close(s.idle)
		s.idle = nil
	}
}

// chosen is the code that refuses the choice of a client, empty where it may be
// made. An answer that is lost refuses it.
func chosen(ctx context.Context, judge capabilityport.TunnelJudge, probed bool) string {
	if judge == nil {
		return tunnel.CodeUnjudged
	}
	answer, err := judge.Client(ctx, probed)
	if err != nil {
		return tunnel.CodeUnjudged
	}
	return answer.Refused
}

// ended classifies the end of a call. An unclassified failure is unknown.
func ended(err error) Done {
	if err == nil {
		return Done{End: endOK}
	}
	done := Done{End: endUnknown}
	var classified *failure.Error
	if !errors.As(err, &classified) {
		return done
	}
	done.Code = classified.Code()
	switch classified.Kind() {
	case failure.Refused, failure.Unavailable:
		done.End = endRefused
	case failure.Failed:
		done.End = endFailed
	}
	return done
}
