package fence

import (
	"context"
	"io"
	"os"
	"os/exec"
	"sync"
	"syscall"
	"time"
)

// Process is one started command. It owns the supervisor, not the command.
type Process struct {
	supervisor *exec.Cmd
	control    *os.File
	writing    sync.Mutex

	setup    chan report
	stopping chan struct{}
	ended    chan struct{} // closed after the supervisor's final report
	result   Result        // read after ended
	settled  bool          // read after ended

	streams []*os.File
	copied  chan bool
}

// Start puts the fence up, asks Check and lets the command run. A *Refusal
// means that it did not run. Any other error means that it may have: the
// returned process, if there is one, still has to be stopped and waited for.
func Start(ctx context.Context, launch Launch) (*Process, error) {
	if ctx == nil || ctx.Err() != nil || launch.Check == nil || launch.Stdout == nil || launch.Stderr == nil {
		return nil, refuse(Admission)
	}
	if err := launch.Plan.check(); err != nil {
		return nil, err
	}
	p := &Process{
		setup:    make(chan report, 4),
		stopping: make(chan struct{}),
		ended:    make(chan struct{}),
		copied:   make(chan bool, 2),
	}
	reports, input, err := p.spawn(launch)
	if err != nil {
		return nil, refuse(Helper)
	}
	go p.receive(reports)
	abandon := func(err error) (*Process, error) {
		// The death of the supervisor ends the stage with it.
		_ = p.supervisor.Process.Kill()
		p.control.Close()
		input.Close()
		for _, stream := range p.streams {
			stream.Close()
		}
		_ = p.supervisor.Wait()
		return nil, err
	}
	if writeFrame(p.control, launch.Plan) != nil {
		return abandon(refuse(Helper))
	}
	switch r := p.await(ctx); r.State {
	case reportArmed:
	case reportRefused:
		return abandon(refuse(r.Reason))
	case "":
		return abandon(refuse(Admission)) // The caller's time ran out before the go.
	default:
		return abandon(ErrUnknown)
	}
	if ctx.Err() != nil || launch.Check() != nil || ctx.Err() != nil {
		return abandon(refuse(Admission))
	}
	for index, target := range []io.Writer{launch.Stdout, launch.Stderr} {
		go p.collect(p.streams[index], target)
	}
	go func() {
		defer input.Close()
		_, _ = input.Write(launch.Input) // A command need not read its input.
	}()
	if p.order(controlGo) != nil {
		return p, ErrUnknown
	}
	switch r := p.await(ctx); r.State {
	case reportStarted:
		return p, nil
	case reportRefused:
		return abandon(refuse(r.Reason))
	}
	return p, ErrUnknown
}

// spawn starts the supervisor with an empty environment and only its pipes.
func (p *Process) spawn(launch Launch) (reports, input *os.File, err error) {
	var opened, theirs []*os.File
	defer func() {
		for _, file := range theirs {
			file.Close()
		}
		if err != nil {
			for _, file := range opened {
				file.Close()
			}
		}
	}()
	// In the order of the supervisor's descriptors; true where it reads.
	var ours []*os.File
	for _, reads := range []bool{true, false, true, false, false} {
		r, w, err := os.Pipe()
		if err != nil {
			return nil, nil, err
		}
		if !reads {
			r, w = w, r
		}
		theirs, ours, opened = append(theirs, r), append(ours, w), append(opened, w)
	}
	p.control, reports, input, p.streams = ours[0], ours[1], ours[2], ours[3:]
	p.supervisor = exec.Command("/proc/self/exe")
	p.supervisor.Args = append([]string{"farol", Command, "supervise"}, launch.extra...)
	p.supervisor.Dir, p.supervisor.Env, p.supervisor.ExtraFiles = "/", []string{}, theirs
	p.supervisor.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return reports, input, p.supervisor.Start()
}

// receive reads up to the final report. The one of a tree that is not clean is
// final too: the supervisor goes on alone, and is reaped whenever it ends.
func (p *Process) receive(reports *os.File) {
	defer close(p.ended)
	defer reports.Close()
	stopping := false
	for {
		var r report
		if readFrame(reports, &r) != nil {
			return
		}
		switch r.State {
		case reportExited:
			p.result.Exited, p.result.Code, p.result.Signal = true, r.Code, r.Signal
		case reportSettled:
			p.settled, p.result.Clean, p.result.Left = true, r.Clean, r.Left
			return
		case reportStopping:
			if !stopping {
				stopping = true
				close(p.stopping)
			}
		default:
			select {
			case p.setup <- r:
			default:
				return
			}
		}
	}
}

// await returns the next setup report, "" when the time is over and "lost" when
// the supervisor ended without one.
func (p *Process) await(ctx context.Context) report {
	select {
	case r := <-p.setup:
		return r
	case <-ctx.Done():
		return report{}
	case <-p.ended:
		select {
		case r := <-p.setup:
			return r
		default:
			return report{State: reportLost}
		}
	}
}

func (p *Process) collect(stream *os.File, target io.Writer) {
	_, err := io.Copy(target, stream)
	p.copied <- err == nil
}

func (p *Process) order(order byte) error {
	p.writing.Lock()
	defer p.writing.Unlock()
	_, err := p.control.Write([]byte{order})
	return err
}

// Kill asks the supervisor to end the whole tree and returns when it has begun.
// A command that had ended by itself is not stopped: Kill then waits for the end
// of what it left and answers os.ErrProcessDone for a clean tree.
func (p *Process) Kill() error {
	// The end of a tree is told within patience of its command's end, which the
	// supervisor may see a little after the order.
	limit := time.After(patience + grace)
	if p.order(controlStop) != nil {
		// A supervisor that is gone has told what it saw, or nothing.
		select {
		case <-p.ended:
		case <-limit:
			return ErrUnknown
		}
	}
	select {
	case <-p.stopping:
		return nil
	case <-p.ended:
	case <-limit:
		return ErrUnknown
	}
	select {
	case <-p.stopping:
		return nil
	default:
	}
	if p.result.Clean && p.result.Exited {
		return os.ErrProcessDone
	}
	return ErrUnknown
}

// Wait returns once, when the tree has ended and the output is read.
func (p *Process) Wait() (Result, error) {
	<-p.ended
	result := p.result
	if p.settled && !result.Clean {
		go func() { _ = p.supervisor.Wait() }()
	} else {
		result.Supervised = p.supervisor.Wait() == nil && result.Clean
		result.Clean = result.Supervised
	}
	p.control.Close()
	// Without a process there is no writer. One that was left may hold a pipe
	// for ever, so its output counts as not drained.
	limit := time.After(time.Second)
	if result.Clean {
		limit = nil
	}
	result.Drained = true
	for range p.streams {
		select {
		case complete := <-p.copied:
			result.Drained = result.Drained && complete
		case <-limit:
			result.Drained = false
			for _, stream := range p.streams {
				stream.Close()
			}
			limit = nil
		}
	}
	for _, stream := range p.streams {
		stream.Close()
	}
	return result, nil
}
