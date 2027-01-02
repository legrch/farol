package task

import (
	"fmt"
	"testing"

	"github.com/legrch/farol/apps/engine/modules/task/domain"
)

func TestProviderSemanticsStayDistinct(t *testing.T) {
	caps := Capabilities{
		Create:   true,
		Continue: true,
		Resume:   true,
		Message:  true,
		Cancel:   true,
	}
	for _, p := range []Provider{Codex, Claude} {
		ref := Reference{
			ThreadID: "thread",
			TurnID:   "turn",
		}
		if p == Claude {
			ref = Reference{
				SessionID:    "session",
				InvocationID: "invocation",
			}
		}
		value := Task{
			binding: Binding{Provider: p},
			run: Run{
				Reference: ref,
				Lifecycle: Completed,
			},
		}
		if value.Allows(Continue, caps) != (p == Codex) || value.Allows(Resume, caps) != (p == Claude) || value.Allows(Message, caps) {
			t.Fatal(p)
		}
		value.run.Lifecycle = Running
		if !value.Allows(Message, caps) || value.Allows(Resume, caps) || value.Allows(Continue, caps) {
			t.Fatal(p)
		}
		value.run.CancelRequested = true
		if value.Allows(Cancel, caps) {
			t.Fatal("duplicate cancel")
		}
	}
}
func TestARunWithoutAReferenceAllowsNothing(t *testing.T) {
	caps := Capabilities{
		Continue: true,
		Resume:   true,
		Message:  true,
		Cancel:   true,
	}
	for _, state := range []Lifecycle{Completed, Running} {
		value := Task{
			binding: Binding{Provider: Codex},
			run:     Run{Lifecycle: state},
		}
		for _, action := range []Action{Continue, Message, Cancel} {
			if value.Allows(action, caps) {
				t.Fatal(state, action)
			}
		}
	}
}
func TestLineageOnlyExtendsSameIdentity(t *testing.T) {
	r := Reference{ThreadID: "thread"}
	if !r.Extend(Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}, Codex) || r.Extend(Reference{ThreadID: "foreign"}, Codex) || r.Extend(Reference{SessionID: "session"}, Codex) {
		t.Fatal("lineage accepted foreign binding")
	}
}
func TestUnknownAndNeedsInputDoNotAuthorizeContinuation(t *testing.T) {
	for _, state := range []Lifecycle{Unknown, NeedsInput, Refused} {
		value := Task{
			binding: Binding{Provider: Codex},
			run: Run{
				Reference: Reference{
					ThreadID: "thread",
					TurnID:   "turn",
				},
				Lifecycle: state,
			},
		}
		if value.Allows(Continue, Capabilities{Continue: true}) {
			t.Fatal(state)
		}
	}
}

func TestAFolderIsBoundByItsPath(t *testing.T) {
	root := Root{
		Path:               "/project",
		Device:             "1",
		Inode:              "2",
		GitCommonDirectory: "/project/.git",
	}
	b := Binding{
		Provider:     Codex,
		ProjectID:    "project",
		Project:      root,
		Writer:       root,
		ConfigDigest: "digest",
	}
	renumbered := b
	renumbered.Project.Device, renumbered.Project.Inode, renumbered.Writer.Device, renumbered.Writer.Inode = "3", "4", "5", "6"
	if !b.Same(renumbered) {
		t.Fatal("a renumbered volume is another folder")
	}
	for name, change := range map[string]func(*Binding){
		"project": func(b *Binding) { b.Project.Path = "/other" },
		"writer":  func(b *Binding) { b.Writer.Path = "/other" },
		"git":     func(b *Binding) { b.Writer.GitCommonDirectory = "/other" },
		"policy":  func(b *Binding) { b.ConfigDigest = "other" },
	} {
		other := renumbered
		change(&other)
		if b.Same(other) {
			t.Fatal(name, "is not compared")
		}
	}
	for lifecycle, pending := range map[Lifecycle]string{
		Running:   "",
		Unknown:   "",
		Completed: "operation",
	} {
		if !(Task{
			binding: b,
			run:     Run{Lifecycle: lifecycle},
		}).Occupies(renumbered.Writer, pending, false) {
			t.Fatal("the folder is free beside", lifecycle, pending)
		}
	}
	if (Task{
		binding: b,
		run:     Run{Lifecycle: Completed},
	}).Occupies(root, "", false) || (Task{
		binding: b,
		run:     Run{Lifecycle: Running},
	}).Occupies(Root{Path: "/other"}, "", false) {
		t.Fatal("the folder is taken by nobody")
	}
}

func TestATaskOccupiesTheFoldersInsideAndAroundItsOwn(t *testing.T) {
	for _, c := range []struct {
		one   string
		other string
		want  bool
	}{
		{"/a/b", "/a/b", true},
		{"/a/b", "/a/b/c/d", true},
		{"/", "/a", true},
		{"/a/b", "/a/bc", false},
		{"/a/b", "/a/c", false},
		{"/a/b", "/a/B", false},
	} {
		for _, pair := range [][2]string{{c.one, c.other}, {c.other, c.one}} {
			running := Task{
				binding: Binding{Writer: Root{Path: pair[0]}},
				run:     Run{Lifecycle: Running},
			}
			if running.Occupies(Root{Path: pair[1]}, "", false) != c.want {
				t.Fatal(pair, "want", c.want)
			}
			running.run.Lifecycle = Completed
			if running.Occupies(Root{Path: pair[1]}, "", false) {
				t.Fatal(pair, "an ended task keeps a folder")
			}
		}
	}
}

func TestARefusalSettlesOnlyWhatLeftNoTrace(t *testing.T) {
	thread, turn := Reference{ThreadID: "thread"}, Reference{
		ThreadID: "thread",
		TurnID:   "turn",
	}
	other, notSent := Receipt{
		State: Rejected,
		Code:  "TASK_PROVIDER_REFUSED",
	}, Receipt{
		State: Rejected,
		Code:  NotSent,
	}
	for _, c := range []struct {
		receipt Receipt
		action  Action
		at      Reference
		want    bool
	}{
		{other, Create, Reference{}, true}, {other, Continue, Reference{}, true}, {other, Create, thread, false},
		{notSent, Continue, Reference{}, true}, {notSent, Create, thread, true}, {notSent, Create, turn, false},
		{notSent, Continue, thread, false}, {notSent, Create, Reference{SessionID: "session"}, false},
		{Receipt{
			State: Uncertain,
			Code:  NotSent,
		}, Create, thread, false},
	} {
		if got := c.receipt.RefusesAfter(c.action, c.at); got != c.want {
			t.Error(c, got)
		}
	}
}

func TestAReceiptThatIsNeverKnownIsToldAsUnknown(t *testing.T) {
	for _, r := range []Receipt{{State: Uncertain}, {
		State: Rejected,
		Code:  "TASK_AUTHORITY_REFUSED",
	}, {
		State: Known,
		Reference: Reference{
			ThreadID: "thread",
			TurnID:   "turn",
		},
		Lifecycle: Running,
	}} {
		if r.Told() != r {
			t.Fatal("told as another outcome", r, r.Told())
		}
	}
	never := Receipt{
		State: Uncertain,
		Code:  NeverKnown,
	}
	if told := (Receipt{
		State: Rejected,
		Code:  NeverKnown,
	}).Told(); told != never || told.Told() != never {
		t.Fatal(told)
	}
}

func TestOwnedIsATaskOfTheOwnerThatNoChatStarted(t *testing.T) {
	chat := Parent{
		ThreadID: "thread",
		TurnID:   "turn",
	}
	for name, c := range map[string]struct {
		parent Parent
		owner  string
		want   bool
	}{
		"own":            {Parent{}, "owner", true},
		"of a chat":      {chat, "owner", false},
		"of another":     {Parent{}, "another", false},
		"without owner":  {Parent{}, "", false},
		"half of a chat": {Parent{ThreadID: "thread"}, "owner", false},
	} {
		if got := Owned("owner", c.parent, AdmissionBinding{OwnerID: c.owner}); got != c.want {
			t.Error(name, got)
		}
	}
}

func TestRowAloneIsARefusalOfOneFolder(t *testing.T) {
	for err, want := range map[error]bool{
		domain.ErrAgentWorkspace:                      true,
		domain.ErrIdentity:                            true,
		domain.ErrAgentProject:                        true,
		fmt.Errorf("wrapped: %w", domain.ErrIdentity): true,
		domain.ErrFullAccess:                          false,
		domain.ErrUnavailable:                         false,
		domain.ErrAgentModel:                          false,
	} {
		if RowAlone(err) != want {
			t.Error(err)
		}
	}
	if RowAlone(nil) {
		t.Error("no error")
	}
}

func TestAbsentIsUnknownWhereTheJournalIsFenced(t *testing.T) {
	for fenced, want := range map[bool]error{
		false: domain.ErrNotFound,
		true:  domain.ErrUnknown,
	} {
		if err := Absent(fenced); err != want {
			t.Error(fenced, err)
		}
	}
}

func TestATaskIsUnsettledWhileItRunsOrAnOutcomeIsUnknown(t *testing.T) {
	for name, c := range map[string]struct {
		lifecycle Lifecycle
		pending   string
		want      bool
	}{
		"running":         {Running, "", true},
		"ended":           {Completed, "", false},
		"ended, pending":  {Completed, "operation", true},
		"refused":         {Refused, "", false},
		"unknown pending": {Unknown, "operation", true},
	} {
		if got := (Task{run: Run{Lifecycle: c.lifecycle}}).Unsettled(c.pending); got != c.want {
			t.Error(name, got)
		}
	}
}

func TestGrantedIsNoneWithoutControl(t *testing.T) {
	all := Capabilities{
		Create:   true,
		Continue: true,
		Resume:   true,
		Message:  true,
		Cancel:   true,
	}
	for control, want := range map[bool]Capabilities{
		true:  all,
		false: {},
	} {
		if got := all.Granted(control); got != want {
			t.Error(control, got)
		}
	}
}

func TestProvenAllowsWhatEachProofShows(t *testing.T) {
	for _, c := range []struct {
		message   bool
		followup  bool
		interrupt bool
		want      Capabilities
	}{
		{},
		{
			message: true,
			want: Capabilities{
				Create:  true,
				Message: true,
			},
		},
		{followup: true},
		{
			message:  true,
			followup: true,
			want: Capabilities{
				Create:   true,
				Continue: true,
				Message:  true,
			},
		},
		{interrupt: true, want: Capabilities{Cancel: true}},
	} {
		if got := Proven(c.message, c.followup, c.interrupt); got != c.want {
			t.Fatal(c, got)
		}
	}
}
