package tunnel

import (
	"context"
	"errors"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/tunnel"

	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/capability"
)

// ProbeCommand picks a file on a host for the choice of a new client.
type ProbeCommand struct {
	Host      Host
	Selection tunnel.Selection
}

// ProbeResult is the number of the job, whose end Observe hands on, or the code
// that refused it.
type ProbeResult struct {
	Refused string
	Job     uint64
}

// Probe asks a file for its version, for the choice of a new client. The choice is
// judged before the file is run and again after it. A refused one binds the
// backend to no host.
func (s *Service) Probe(ctx context.Context, command ProbeCommand) (*ProbeResult, error) {
	if code := s.fits(command.Host); code != "" {
		return &ProbeResult{Refused: code}, nil
	}
	judge := s.judged()
	if code := chosen(ctx, judge, false); code != "" {
		return &ProbeResult{Refused: code}, nil
	}
	owner, code := s.use(command.Host)
	if code != "" {
		return &ProbeResult{Refused: code}, nil
	}
	return s.job(func(ctx context.Context) Done {
		probed, err := owner.Probe(ctx, command.Selection)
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

// end is what one longer call came to.
type end string

// The ends of a longer call.
const (
	endOK      end = "ok"
	endRefused end = "refused"
	endFailed  end = "failed"
	endUnknown end = "unknown"
)

// Done is the end of one job. Probed is set only of one that ended well.
type Done struct {
	Job    uint64
	End    end
	Code   string
	Probed tunnel.Probed
}

// job runs one longer call. Its result goes through the queue under the number
// answered now.
func (s *Service) job(run func(context.Context) Done) *ProbeResult {
	s.mutex.lock()
	if s.shut {
		s.mutex.unlock()
		return &ProbeResult{Refused: withdrawn}
	}
	s.number++
	number := s.number
	s.jobs++
	s.mutex.unlock()
	go func() {
		defer s.leave()
		done := run(s.stop)
		done.Job = number
		s.queue.push(item{done: &done})
	}()
	return &ProbeResult{Job: number}
}

// leave ends one job.
func (s *Service) leave() {
	s.mutex.lock()
	defer s.mutex.unlock()
	if s.jobs--; s.jobs == 0 && s.idle != nil {
		close(s.idle)
		s.idle = nil
	}
}

// chosen is the code that refuses the choice of a client, empty where it may be
// made. An answer that is lost refuses it.
func chosen(ctx context.Context, judge capability.TunnelJudge, probed bool) string {
	if judge == nil {
		return unjudged
	}
	answer, err := judge.Client(ctx, probed)
	if err != nil {
		return unjudged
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

// fits is the code that refuses host, empty for the host of the owner there is and
// for any host before there is one. It builds nothing.
func (s *Service) fits(host Host) string {
	s.mutex.lock()
	defer s.mutex.unlock()
	switch {
	case s.shut:
		return withdrawn
	case s.owner != nil && s.host != host:
		return unusable
	}
	return ""
}
