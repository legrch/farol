package process

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/legrch/farol/apps/engine/kernel/app/pkg/clock"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/authority"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/process"
)

// A login environment may be larger than the restricted environment.
const (
	fullVariables     = 1024
	fullVariableBytes = 256 * 1024
)

type fullLaunch struct {
	*Prepared
	participant authority.Participant
	approval    authority.Approval
}

func (f *fullLaunch) MatchesPolicy(s authority.Snapshot) bool {
	return s.Participant != nil && s.Approval != nil && authority.SameParticipantCeiling(f.participant, *s.Participant) && authority.SameApprovalPolicy(f.approval, *s.Approval)
}

// Full prepares an ordinary login command. The preparation never executes a
// startup file, and no part of the environment is persisted except in the digest.
func Full(lifetime context.Context, now clock.Clock, s authority.Snapshot, input process.ShellInput, cwd, shell string, environment []string) (clientport.Prepared, error) {
	refused := &domain.NativeFailure{Reason: domain.RefusalAdmissionPolicy}
	if lifetime == nil || lifetime.Err() != nil || now == nil || s.Participant == nil || s.Approval == nil ||
		s.Participant.Grant.Commands != authority.FullCommands || s.Approval.Commands != authority.FullCommands ||
		len(shell) > 4096 || !filepath.IsAbs(shell) || !utf8.ValidString(shell) || strings.ContainsRune(shell, 0) ||
		len(input.Command) == 0 || len(input.Command) > commandTextBytes || strings.ContainsRune(input.Command, 0) || !utf8.ValidString(input.Command) ||
		input.KeepStdinOpen && input.Stdin != "" || len(input.Stdin) > 256*1024 || !utf8.ValidString(input.Stdin) || len(environment) > fullVariables {
		return nil, refused
	}
	size := 0
	for _, entry := range environment {
		name, _, ok := strings.Cut(entry, "=")
		size += len(entry)
		if !ok || !watchdogVariableName.MatchString(name) || !utf8.ValidString(entry) || strings.ContainsRune(entry, 0) || size > fullVariableBytes {
			return nil, refused
		}
	}
	dir, err := os.Stat(cwd)
	if err != nil || !dir.IsDir() {
		return nil, &domain.NativeFailure{Reason: domain.RefusalDirectoryPolicy}
	}
	cwd, err = filepath.EvalSymlinks(cwd)
	if err != nil {
		return nil, &domain.NativeFailure{Reason: domain.RefusalDirectoryPolicy}
	}
	resolved, err := os.Stat(cwd)
	if err != nil || !os.SameFile(dir, resolved) {
		return nil, &domain.NativeFailure{Reason: domain.RefusalDirectoryPolicy}
	}
	engine, err := os.Executable()
	if err != nil {
		return nil, refused
	}
	if runtime.GOOS == "linux" {
		engine = "/proc/self/exe"
	}
	command := copyCommand(Command{
		KeepStdinOpen: input.KeepStdinOpen,
		WorkspaceID:   input.WorkspaceID,
		Cwd:           cwd,
		Executable:    shell,
		Args:          []string{"-l", "-c", input.Command},
		Environment:   environment,
		Input:         []byte(input.Stdin),
		Write:         true,
	})
	id, err := fullDigest(command)
	seal := process.Seal{
		Digest:      id,
		Full:        true,
		Write:       true,
		Cwd:         cwd,
		WorkspaceID: input.WorkspaceID,
	}
	if err != nil || !seal.Recordable() {
		return nil, refused
	}
	boundary := &fullBoundary{watchdogBoundary{
		engine:    ExecutablePin{Path: engine},
		execution: lifetime,
		clock:     now,
		host:      fullHost{interactive: input.KeepStdinOpen},
	}}
	prepared := &Prepared{
		command:   command,
		seal:      seal,
		boundary:  boundary,
		clock:     now,
		execution: lifetime,
		schedule:  func(d time.Duration, f func()) timer { return time.AfterFunc(d, f) },
	}
	return &fullLaunch{prepared, s.Participant.Clone(), s.Approval.Clone()}, nil
}

func fullDigest(command Command) (string, error) {
	id, err := nativeCommandDigest(command)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256([]byte(fullPrepare + "\x00" + id))
	return hex.EncodeToString(sum[:]), nil
}

type fullHost struct {
	interactive bool
}

func (h fullHost) Start(ctx context.Context, engine ExecutablePin, cwd string, check func() error) (watchdogProcess, watchdogChannel, error) {
	return startWithInput(ctx, engine.Path, cwd, check, h.interactive)
}

type fullBoundary struct {
	watchdogBoundary
}

func (b *fullBoundary) StartLease(ctx context.Context, command Command, request clientport.Spawn, stdout, stderr io.Writer) (owned, error) {
	now := b.clock.Now()
	id, err := fullDigest(command)
	if err != nil || request.Check == nil || !now.Before(request.Deadline) || request.Deadline.After(now.Add(authority.FullExecutionLifetime)) {
		return nil, &domain.NativeFailure{Reason: domain.RefusalAdmissionPolicy}
	}
	bounded, cancel := context.WithDeadline(b.execution, request.Deadline)
	kind := fullPrepare
	if command.KeepStdinOpen {
		kind = openPrepare
	}
	return b.supervise(ctx, bounded, cancel, command, request, stdout, stderr, watchdogLaunch{
		kind:       kind,
		id:         id,
		executable: command.Executable,
		args:       command.Args,
		supervised: true,
	})
}
