package folder

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	wire "github.com/legrch/farol/gen/desktop/v1"
	service "github.com/legrch/farol/modules/computer/app/services/folder"
	"github.com/legrch/farol/modules/computer/domain/authority"
	rules "github.com/legrch/farol/modules/computer/domain/folder"
	"github.com/legrch/farol/pkg/exchange"
	"github.com/legrch/farol/pkg/kernel/domain/fence"
	"github.com/legrch/farol/transport/desktop"
)

// Commands is the folder owner as the desktop reaches it.
type Commands interface {
	Discard(context.Context, service.DiscardCommand) (*service.DiscardResult, error)
	Pick(context.Context, service.PickCommand) (*service.PickResult, error)
	Add(context.Context, service.AddCommand) (*service.AddResult, error)
	Check(context.Context, service.CheckCommand) (*service.CheckResult, error)
	Verify(context.Context, service.VerifyCommand) (*service.VerifyResult, error)
	Withdraw(context.Context, service.WithdrawCommand) (*service.WithdrawResult, error)
	List(context.Context, service.ListQuery) (*service.ListResult, error)
	Search(context.Context, service.SearchQuery) (*service.SearchResult, error)
	Prepare(context.Context, service.PrepareCommand) (*service.PrepareResult, error)
	Preview(context.Context, service.PreviewCommand) (*service.PreviewResult, error)
	Cancel(context.Context, service.CancelCommand) (*service.CancelResult, error)
	Apply(context.Context, service.ApplyCommand) (*service.ApplyResult, error)
	Observe(context.Context, service.ObserveQuery) (*service.ObserveResult, error)
	Acknowledge(context.Context, service.AcknowledgeCommand) (*service.AcknowledgeResult, error)
}

var _ Commands = (*service.Service)(nil)

// Wire is the desktop route of the folder commands, one method for each. A
// command that can change something consumes its operation ID before it runs
// and answers with the settings document as it then stands.
type Wire struct {
	Folders Commands
	// Shown is the settings document as it stands.
	Shown func(context.Context) (wire.SettingsDocumentState, error)
	// Claim consumes an effect's operation ID; see policy.Lifetime.
	Claim func(string) error
	// Facts is what the desktop pushed of itself and what holds the connector's
	// slot. No request says any of it: its facts are not read, and go once no
	// desktop sends them. An edit under way is not in it, for every edit is made
	// by the owner of the folders, who sees it.
	Facts func() service.Facts
	// Reserve holds the authority while a folder is approved, verified or
	// withdrawn; false where another holds it.
	Reserve func(context.Context) (release func(), held bool)
	// Enter enters one edit beside the desktop's tasks; false where nothing is
	// admitted or a drain holds edits off.
	Enter func(operation string) (leave func(), entered bool)
}

// codeRepeated answers an operation ID already consumed, as the document's own
// effects do. It is no answer about what that operation did: the desktop reads
// it as unknown.
const codeRepeated = "settings_document_repeated"

// elsewhere refuses a command beside another change of the authority: nothing was
// asked of the owner of the folders.
func elsewhere() service.Outcome {
	return service.Outcome{Status: service.Refused, Code: rules.CodeAuthority}
}

// reserved runs one command under the reservation of the authority, and nothing
// where another holds it.
func (a Wire) reserved(ctx context.Context, run func() error) error {
	release, taken := a.Reserve(ctx)
	if !taken {
		return nil
	}
	defer release()
	return run()
}

var names = map[service.Status]string{service.Done: "done", service.Refused: "refused", service.Unknown: "unknown"}

// NewID names a pick, a folder or a preview, in the form the settings file and
// the window require of one: a version 4 UUID.
func NewID() string {
	var b [16]byte
	// It never fails: the process ends where no randomness can be read.
	_, _ = rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func value(text *string) string {
	if text == nil {
		return ""
	}
	return *text
}

func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}

func identity(in *wire.FolderRootIdentity) *authority.RootIdentity {
	if in == nil {
		return nil
	}
	return &authority.RootIdentity{Device: in.Device, Inode: in.Inode}
}

func asPicked(in wire.FolderPicked) service.Picked {
	out := service.Picked{Answer: service.PickAnswer(in.Answer), Root: value(in.Root), Label: value(in.Label)}
	if measured := identity(in.Identity); measured != nil {
		out.Identity = *measured
	}
	return out
}

// shown is the document an answer carries. The command is over, so a request
// that ended meanwhile does not take its answer away.
func (a Wire) shown(ctx context.Context) (wire.SettingsDocumentState, error) {
	return a.Shown(context.WithoutCancel(ctx))
}

// answer is the plain answer of one outcome.
func (a Wire) answer(ctx context.Context, outcome service.Outcome) (*desktop.Outcome, error) {
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	return desktop.Result(wire.FolderAnswer{Status: names[outcome.Status], Code: optional(outcome.Code), State: state}, nil)
}

func (a Wire) discard(ctx context.Context, body wire.FolderRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Discard(ctx, service.DiscardCommand{Facts: a.Facts()})
	if err != nil {
		return nil, err
	}
	return a.answer(ctx, result.Outcome)
}

func (a Wire) pick(ctx context.Context, body wire.FolderPickRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Pick(ctx, service.PickCommand{Facts: a.Facts(), Picked: asPicked(body.Picked)})
	if err != nil {
		return nil, err
	}
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	return desktop.Result(wire.FolderPickAnswer{Status: names[result.Status], Code: optional(result.Code), State: state,
		SelectionId: optional(result.SelectionID), DisplayPath: optional(result.DisplayPath)}, nil)
}

func (a Wire) add(ctx context.Context, body wire.FolderAddRequest) (*desktop.Outcome, error) {
	command := service.AddCommand{SelectionID: value(body.SelectionId), Access: authority.Access(value(body.Access))}
	if body.Picked != nil {
		chosen := asPicked(*body.Picked)
		command.Picked = &chosen
	}
	result := &service.AddResult{Outcome: elsewhere()}
	if err := a.reserved(ctx, func() (err error) {
		command.Facts = a.Facts()
		result, err = a.Folders.Add(ctx, command)
		return err
	}); err != nil {
		return nil, err
	}
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	return desktop.Result(wire.FolderAddAnswer{Status: names[result.Status], Code: optional(result.Code), State: state,
		WorkspaceId: optional(result.WorkspaceID)}, nil)
}

func (a Wire) check(ctx context.Context, body wire.FolderCheckRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Check(ctx, service.CheckCommand{WorkspaceID: body.WorkspaceId, CheckID: value(body.CheckId)})
	if err != nil {
		return nil, err
	}
	return a.answer(ctx, result.Outcome)
}

func (a Wire) verify(ctx context.Context, body wire.FolderVerifyRequest) (*desktop.Outcome, error) {
	command := service.VerifyCommand{WorkspaceID: body.WorkspaceId, CheckID: value(body.CheckId),
		Confirms: identity(body.Confirms), Runtime: value(body.Runtime)}
	if body.ExpectedRevision != nil {
		revision, err := strconv.ParseUint(*body.ExpectedRevision, 10, 64)
		if err != nil {
			return desktop.InvalidRequest()
		}
		command.ExpectedRevision = &revision
	}
	result := &service.VerifyResult{Outcome: elsewhere()}
	if err := a.reserved(ctx, func() (err error) {
		command.Facts = a.Facts()
		result, err = a.Folders.Verify(ctx, command)
		return err
	}); err != nil {
		return nil, err
	}
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	return desktop.Result(wire.FolderVerifyAnswer{Status: names[result.Status], Code: optional(result.Code), State: state,
		WritableByOthers: result.WritableByOthers, Drift: optional(string(result.Drift))}, nil)
}

func (a Wire) withdraw(ctx context.Context, body wire.FolderRequest) (*desktop.Outcome, error) {
	result := &service.WithdrawResult{Outcome: elsewhere()}
	if err := a.reserved(ctx, func() (err error) {
		result, err = a.Folders.Withdraw(ctx, service.WithdrawCommand{Facts: a.Facts()})
		return err
	}); err != nil {
		return nil, err
	}
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	drifts := make([]string, 0, len(result.Drifts))
	for _, drift := range result.Drifts {
		drifts = append(drifts, string(drift))
	}
	return desktop.Result(wire.FolderWithdrawAnswer{Status: names[result.Status], Code: optional(result.Code), State: state,
		Settled: result.Settled, Drifts: drifts, Vanished: uint32(result.Vanished), Withdrawn: result.Withdrawn,
		Unmeasured: append([]string{}, result.Unmeasured...)}, nil)
}

func (a Wire) list(ctx context.Context, body wire.FolderListRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.List(ctx, service.ListQuery{WorkspaceID: body.WorkspaceId, RelativePath: body.RelativePath})
	if err != nil {
		return nil, err
	}
	entries, err := json.Marshal(append([]string{}, result.Entries...))
	if err != nil {
		return nil, err
	}
	return desktop.Result(wire.FolderListAnswer{Status: names[result.Status], Code: optional(result.Code),
		Entries: entries, Truncated: result.Truncated}, nil)
}

func (a Wire) search(ctx context.Context, body wire.FolderSearchRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Search(ctx, service.SearchQuery{WorkspaceID: body.WorkspaceId, RelativePath: body.RelativePath, Pattern: body.Pattern})
	if err != nil {
		return nil, err
	}
	matches := make([]wire.ComputerSearchMatch, 0, len(result.Matches))
	for _, match := range result.Matches {
		matches = append(matches, wire.ComputerSearchMatch{Path: match.Path, Line: desktop.Decimal(match.Line), Text: match.Text, Truncated: match.Truncated})
	}
	return desktop.Result(wire.FolderSearchAnswer{Status: names[result.Status], Code: optional(result.Code),
		Matches: matches, ResultLimited: result.ResultLimited, ScanLimited: result.ScanLimited}, nil)
}

func (a Wire) previewed(ctx context.Context, outcome service.Outcome, found *service.Preview) (*desktop.Outcome, error) {
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := wire.FolderPreviewAnswer{Status: names[outcome.Status], Code: optional(outcome.Code), State: state}
	if found != nil {
		out.Preview = &wire.FolderPreview{OperationId: found.OperationID, WorkspaceId: found.WorkspaceID, RelativePath: found.RelativePath,
			Bytes: desktop.Decimal(found.Bytes), BeforeSHA256: found.BeforeSHA256, ExpiresAt: found.ExpiresAt}
	}
	return desktop.Result(out, nil)
}

// prepare answers the waiting preview, or the folder whose file the desktop
// has to choose. The folder is the one of the document the answer carries, so
// no path travels beside it.
func (a Wire) prepare(ctx context.Context, body wire.FolderPrepareRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Prepare(ctx, service.PrepareCommand{Facts: a.Facts(), WorkspaceID: body.WorkspaceId})
	if err != nil {
		return nil, err
	}
	return a.previewed(ctx, result.Outcome, result.Preview)
}

func (a Wire) preview(ctx context.Context, body wire.FolderPreviewRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Preview(ctx, service.PreviewCommand{WorkspaceID: body.WorkspaceId,
		Answer: service.PickAnswer(body.Answer), Path: value(body.Path)})
	if err != nil {
		return nil, err
	}
	return a.previewed(ctx, result.Outcome, result.Preview)
}

func (a Wire) cancel(ctx context.Context, body wire.FolderCancelRequest) (*desktop.Outcome, error) {
	result, err := a.Folders.Cancel(ctx, service.CancelCommand{OperationID: body.OperationId})
	if err != nil {
		return nil, err
	}
	return a.answer(ctx, result.Outcome)
}

func (a Wire) mutated(ctx context.Context, outcome service.Outcome, mutation *service.Mutation) (*desktop.Outcome, error) {
	state, err := a.shown(ctx)
	if err != nil {
		return nil, err
	}
	out := wire.FolderMutationAnswer{Status: names[outcome.Status], Code: optional(outcome.Code), State: state}
	if mutation != nil {
		out.Mutation = &wire.FolderMutation{OperationId: mutation.OperationID, WorkspaceId: mutation.WorkspaceID,
			RelativePath: mutation.RelativePath, Operation: mutation.Operation, Bytes: desktop.Decimal(mutation.Bytes),
			Replacements: mutation.Replacements, BeforeSHA256: mutation.BeforeSHA256, AfterSHA256: mutation.AfterSHA256,
			ResultRetention: mutation.ResultRetention, Redelivered: mutation.Redelivered}
	}
	return desktop.Result(out, nil)
}

// bounded is the request under the deadline its caller advertises, at most 15
// seconds away: an edit and its retained outcome are not waited for longer.
func bounded(ctx context.Context, deadline string) (context.Context, context.CancelFunc, bool) {
	until, err := exchange.Deadline(desktop.Uint(deadline))
	if err != nil {
		return nil, nil, false
	}
	call, done := context.WithDeadline(ctx, until)
	return call, done, true
}

func (a Wire) apply(ctx context.Context, body wire.FolderApplyRequest) (*desktop.Outcome, error) {
	call, done, ok := bounded(ctx, body.DeadlineMillis)
	if !ok {
		return desktop.InvalidRequest()
	}
	defer done()
	leave, entered := a.Enter(body.OperationId)
	if !entered {
		return a.mutated(ctx, service.Outcome{Status: service.Refused, Code: rules.CodeInProgress}, nil)
	}
	defer leave()
	result, err := a.Folders.Apply(call, service.ApplyCommand{Facts: a.Facts(), OperationID: body.OperationId,
		OldText: body.OldText, NewText: body.NewText})
	if err != nil {
		return nil, err
	}
	return a.mutated(ctx, result.Outcome, result.Mutation)
}

func (a Wire) observe(ctx context.Context, body wire.FolderResultRequest) (*desktop.Outcome, error) {
	call, done, ok := bounded(ctx, body.DeadlineMillis)
	if !ok {
		return desktop.InvalidRequest()
	}
	defer done()
	result, err := a.Folders.Observe(call, service.ObserveQuery{Facts: a.Facts(), OperationID: body.OperationId})
	if err != nil {
		return nil, err
	}
	return a.mutated(ctx, result.Outcome, result.Mutation)
}

func (a Wire) acknowledge(ctx context.Context, body wire.FolderResultRequest) (*desktop.Outcome, error) {
	call, done, ok := bounded(ctx, body.DeadlineMillis)
	if !ok {
		return desktop.InvalidRequest()
	}
	defer done()
	result, err := a.Folders.Acknowledge(call, service.AcknowledgeCommand{Facts: a.Facts(), OperationID: body.OperationId})
	if err != nil {
		return nil, err
	}
	return a.answer(ctx, result.Outcome)
}

// read is the method of one query, which consumes no operation ID.
func read[In any](shape string, run func(context.Context, In) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var body In
		if !desktop.DecodeRead(request, shape, &body) {
			return desktop.InvalidRequest()
		}
		return run(ctx, body)
	}}
}

// effect is the method of one command. Its operation ID is consumed before the
// command runs, and a repeated one runs nothing.
func effect[In any](claim func(string) error, shape string, run func(context.Context, In) (*desktop.Outcome, error)) desktop.Method {
	return desktop.Method{Concurrent: true, Handle: func(ctx context.Context, request desktop.Request) (*desktop.Outcome, error) {
		var body In
		if request.OperationID == "" || desktop.DecodeBody(request, shape, &body) != nil {
			return desktop.InvalidRequest()
		}
		switch err := claim(request.OperationID); {
		case errors.Is(err, fence.ErrReused):
			return &desktop.Outcome{Status: "refused", Code: codeRepeated}, nil
		case err != nil:
			return desktop.InvalidRequest()
		}
		return run(ctx, body)
	}}
}

// Methods are the folder methods. A command waits for a picker's file, a read or
// the settings owner's turn, so none of them holds the ordinary lane.
func (a Wire) Methods() map[string]desktop.Method {
	return map[string]desktop.Method{
		"computer.folder.discard":     effect(a.Claim, "FolderRequest", a.discard),
		"computer.folder.pick":        effect(a.Claim, "FolderPickRequest", a.pick),
		"computer.folder.add":         effect(a.Claim, "FolderAddRequest", a.add),
		"computer.folder.check":       effect(a.Claim, "FolderCheckRequest", a.check),
		"computer.folder.verify":      effect(a.Claim, "FolderVerifyRequest", a.verify),
		"computer.folder.withdraw":    effect(a.Claim, "FolderRequest", a.withdraw),
		"computer.folder.list":        read("FolderListRequest", a.list),
		"computer.folder.search":      read("FolderSearchRequest", a.search),
		"computer.folder.prepare":     effect(a.Claim, "FolderPrepareRequest", a.prepare),
		"computer.folder.preview":     effect(a.Claim, "FolderPreviewRequest", a.preview),
		"computer.folder.cancel":      effect(a.Claim, "FolderCancelRequest", a.cancel),
		"computer.folder.apply":       effect(a.Claim, "FolderApplyRequest", a.apply),
		"computer.folder.observe":     effect(a.Claim, "FolderResultRequest", a.observe),
		"computer.folder.acknowledge": effect(a.Claim, "FolderResultRequest", a.acknowledge),
	}
}
