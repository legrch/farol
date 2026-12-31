package route

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/legrch/farol/apps/engine/modules/task/app/ports/client"
	"github.com/legrch/farol/apps/engine/modules/task/app/ports/peer"
	"github.com/legrch/farol/apps/engine/modules/task/domain"
	"github.com/legrch/farol/apps/engine/modules/task/domain/codex"
	"github.com/legrch/farol/apps/engine/modules/task/domain/source"
	"github.com/legrch/farol/apps/engine/modules/task/domain/task"
)

// ApproveCommand is everything the owner says of a route. The turn is taken as he
// gives it: the thread is asked for, its turns are not.
type ApproveCommand struct{ codex.Choice }

// ApproveResult is its answer. What was approved is there where it is saved.
type ApproveResult struct {
	Outcome
	ProjectID, ProjectRoot string
	ExpiresAt              time.Time
}

// Approve proves a route over the current settings and saves it for twelve
// hours. The same command again proves and saves it anew. A refusal saved
// nothing.
func (s *Service) Approve(ctx context.Context, cmd ApproveCommand) (*ApproveResult, error) {
	if !cmd.Valid() {
		return &ApproveResult{Outcome: refused(codex.InputInvalid)}, nil
	}
	// Everything before the save has one budget, the first look included.
	checking, cancel := s.d.WithTimeout(ctx, budget)
	defer cancel()
	// Read before the lane is taken, so that an approval which is under way always
	// has its revision: whatever is cleared meanwhile moves the settings past it.
	shown, err := s.d.Settings.Facts(checking)
	if err != nil {
		return &ApproveResult{Outcome: refused(codex.SettingsUnavailable)}, nil
	}
	leave := s.enter()
	if leave == nil {
		return &ApproveResult{Outcome: refused(codex.ChangeInProgress)}, nil
	}
	defer leave()
	proven, err := s.prove(checking, cmd.Choice, shown)
	if err == nil {
		err = checking.Err()
	}
	if err != nil {
		var failed *domain.CodexFailure
		if errors.As(err, &failed) {
			return &ApproveResult{Outcome: Outcome{Status: Refused, Code: failed.Code, Detail: failed.Detail}}, nil
		}
		return &ApproveResult{Outcome: refused(codex.RouteUnavailable)}, nil
	}
	approved := s.d.Now().Truncate(time.Millisecond)
	expires := approved.Add(codex.RouteLifetime)
	proven.route.ApprovedAtMillis, proven.route.ExpiresAtMillis = approved.UnixMilli(), expires.UnixMilli()
	result := &ApproveResult{Outcome: answered(s.d.Settings.Record(ctx, proven.route, proven.revision))}
	if result.Status == Done {
		result.ProjectID, result.ProjectRoot, result.ExpiresAt = proven.route.ProjectID, proven.route.Project.Path, expires
	}
	return result, nil
}

type proof struct {
	route    peer.Route
	revision uint64
}

// prove makes every check that needs no write. Its error is a *domain.CodexFailure, or
// what ended the call.
func (s *Service) prove(ctx context.Context, choice codex.Choice, shown peer.RouteFacts) (*proof, error) {
	if code, err := s.d.Settings.Admits(ctx); err != nil {
		return nil, &domain.CodexFailure{Code: codex.SettingsUnavailable}
	} else if code != "" {
		return nil, &domain.CodexFailure{Code: code}
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	facts, err := s.d.Decoder.Decode(slices.Clone(shown.Settings))
	if err != nil || facts.Status != "parsed" {
		return nil, &domain.CodexFailure{Code: codex.SettingsUnavailable}
	}
	model, err := s.d.Models.ResolveTaskSourceModel(ctx, slices.Clone(facts.Tasks))
	if err != nil || model.Status != "ready" {
		return nil, codex.RefuseRoute(codex.ModelPolicy)
	}
	if member(facts.NativeHosts.Host, "localVerification") == nil {
		return nil, &domain.CodexFailure{Code: codex.HostNotConfigured}
	}
	folder, err := admitted(facts, choice)
	if err != nil {
		return nil, err
	}
	writer, err := s.d.Folders.Measure(folder.Root)
	if err != nil {
		return nil, codex.RefuseRoute(codex.WorkspaceIdentity)
	}
	writer.GitCommonDirectory = text(folder.GitMetadata, "commonDirectory")
	if s.d.Folders.Shares(ctx, writer) != nil {
		return nil, codex.RefuseRoute(codex.GitIdentity)
	}
	selected, ok := selection(facts)
	if !ok {
		return nil, &domain.CodexFailure{Code: codex.HostRecheck}
	}
	probed, err := s.d.Probe.Probe(ctx, selected)
	if err != nil {
		return nil, err
	}
	if !probed.Proves(selected) {
		return nil, &domain.CodexFailure{Code: codex.HostRecheck}
	}
	computer, _ := strconv.ParseUint(facts.Computer.Generation, 10, 64)
	host, _ := strconv.ParseUint(facts.NativeHosts.Generation, 10, 64)
	route := peer.Route{Transport: codex.Transport, SocketPath: codex.ControlSocket(s.d.Home), ExpectedCodexHome: s.d.Home,
		WorkspaceID: choice.WorkspaceID, ThreadID: choice.ThreadID, TurnID: choice.TurnID, Writer: writer,
		Sandbox: choice.Sandbox, ApprovalPolicy: codex.OnRequest, ComputerGeneration: computer, HostGeneration: host}
	attached, err := s.d.Connections.Attach(ctx, client.CodexHost{Executable: probed.Path, SHA256: probed.SHA256, Socket: route.SocketPath, Home: s.d.Home})
	if err != nil {
		return nil, err
	}
	route.ProjectID, route.Project, err = s.followed(ctx, attached, choice, writer)
	if err == nil {
		err = attached.Same(ctx)
	}
	// Until its end was seen the proxy may still speak to Codex.
	if attached.Close() != nil {
		return nil, &domain.CodexFailure{Code: codex.RouteUnavailable}
	}
	if err != nil {
		return nil, err
	}
	// Codex was asked for a while; the folders are still those that were measured.
	if s.d.Folders.Shares(ctx, writer) != nil {
		return nil, codex.RefuseRoute(codex.WorkspaceIdentity)
	}
	if s.d.Folders.Shares(ctx, route.Project) != nil {
		return nil, codex.RefuseRoute(codex.ProjectRoot)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return &proof{route: route, revision: shown.Revision}, nil
}

// followed is the project that the owner chose, or that of the thread he chose,
// with the one of its folders that shares its history with the approved folder.
func (s *Service) followed(ctx context.Context, attached client.CodexConnection, choice codex.Choice, writer task.Root) (string, task.Root, error) {
	id := choice.ProjectID
	if choice.ThreadID != "" {
		thread, err := attached.Thread(ctx, choice.ThreadID)
		if err != nil {
			return "", task.Root{}, err
		}
		if thread.ID != choice.ThreadID || thread.Directory != writer.Path || id != "" && thread.ProjectID != id {
			return "", task.Root{}, &domain.CodexFailure{Code: codex.ObservationRefused}
		}
		id = thread.ProjectID
	}
	if !codex.SavedProject(id) {
		return "", task.Root{}, codex.RefuseRoute(codex.ProjectCatalogue)
	}
	listed, err := attached.Projects(ctx)
	if err != nil {
		return "", task.Root{}, err
	}
	roots := codex.RootsOf(listed, id)
	if len(roots) == 0 {
		return "", task.Root{}, codex.RefuseRoute(codex.ProjectCatalogue)
	}
	// The approved folder itself, where the project has it, is the plainest one.
	if at := slices.Index(roots, writer.Path); at > 0 {
		roots[0], roots[at] = roots[at], roots[0]
	}
	check := codex.ProjectRoot
	for _, path := range roots {
		root, err := s.d.Folders.Measure(path)
		if err != nil {
			continue
		}
		root.GitCommonDirectory = writer.GitCommonDirectory
		if s.d.Folders.Shares(ctx, root) == nil {
			return id, root, nil
		}
		check = codex.GitIdentity
	}
	return "", task.Root{}, codex.RefuseRoute(check)
}

// admitted is the chosen folder where the settings allow a route over it. The
// exclusion check precedes verification because changing exclusions clears it.
func admitted(facts client.TaskCurrentSettingsFacts, choice codex.Choice) (*source.Workspace, error) {
	at := slices.IndexFunc(facts.Computer.Workspaces, func(w source.Workspace) bool { return w.WorkspaceID == choice.WorkspaceID })
	if at < 0 {
		return nil, codex.RefuseRoute(codex.WorkspaceIdentity)
	}
	folder := &facts.Computer.Workspaces[at]
	// The shared server can read outside the writer too. Give the owner
	// only the folder name, without disclosing its absolute path.
	for _, w := range facts.Computer.Workspaces {
		if len(w.ExcludedPaths) != 0 {
			excluded := strings.TrimRight(w.ExcludedPaths[0], "/")
			name := strconv.Quote(excluded[strings.LastIndexByte(excluded, '/')+1:])
			return nil, codex.RefuseRoute("This agent cannot keep the excluded folder " + name + " private.")
		}
	}
	verified := member(facts.Setup.Verified)
	if member(folder.RootIdentity) == nil || text(folder.GitMetadata, "commonDirectory") == "" ||
		text(verified, "workspaceId") != choice.WorkspaceID || !counts(verified["configRevision"], facts.Computer.Generation) ||
		choice.Sandbox == codex.WorkspaceWrite && folder.Access != "write" {
		return nil, codex.RefuseRoute(codex.WorkspaceIdentity)
	}
	if folder.GitHistoryApproved == nil || !*folder.GitHistoryApproved {
		return nil, codex.RefuseRoute(codex.GitHistory)
	}
	return folder, nil
}

// selection is the saved Codex with its saved proof, false where that proof is of
// another generation or of no handoff.
func selection(facts client.TaskCurrentSettingsFacts) (codex.Selected, bool) {
	host := facts.NativeHosts.Host
	proven := member(host, "taskSource")
	handoff := member(proven, "evidence", "handoff")
	selected := codex.Selected{Path: text(host, "executablePath"), SHA256: text(host, "executableSha256"), Version: text(host, "version"),
		Protocol: text(host, "protocol"), SchemaSHA256: text(host, "schemaSha256"), HandoffSHA256: text(member(handoff, "contract"), "schemaSha256")}
	return selected, text(handoff, "status") == "supported" && counts(proven["hostGeneration"], facts.NativeHosts.Generation)
}

func member(value any, keys ...string) map[string]any {
	object, _ := value.(map[string]any)
	for _, key := range keys {
		object, _ = object[key].(map[string]any)
	}
	return object
}

func text(object any, key string) string {
	value, _ := member(object)[key].(string)
	return value
}

// counts reports a saved number that is this generation. The decoder keeps its
// exact spelling.
func counts(value any, generation string) bool {
	number, _ := value.(task.SettingsNumber)
	read, err := strconv.ParseFloat(string(number), 64)
	expected, bad := strconv.ParseUint(generation, 10, 53)
	return err == nil && bad == nil && expected > 0 && read == float64(expected)
}

// enter takes the lane without waiting for it; nil says that an approval is under
// way.
func (s *Service) enter() (leave func()) {
	select {
	case s.lane <- struct{}{}:
		return func() { <-s.lane }
	default:
		return nil
	}
}
