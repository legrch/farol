package peer

import (
	"context"

	"github.com/legrch/farol/apps/engine/modules/chat/domain/turn"
)

// TaskOutcome is the closed answer of the task registry. The zero value is no
// answer and counts as TaskUnreadable.
type TaskOutcome uint8

const (
	// TaskDone: the registry holds what was asked.
	TaskDone TaskOutcome = iota + 1
	// TaskRefused: certainly nothing was written.
	TaskRefused
	// TaskUnreadable: it may have been written.
	TaskUnreadable
)

// TaskAnswer is what came back of one call. Code is the registry's own code of a
// refusal or an unproven write, when it has one.
type TaskAnswer struct {
	Outcome TaskOutcome
	Code    turn.Code
}

// TaskTurn names one turn to the registry: the host thread, the admission of its
// task and the epoch Chat numbered the turn with. The admission keeps a late
// write of a closed task away from the task that was admitted again for the same
// thread.
type TaskTurn struct {
	Thread, Admission string
	Epoch             uint64
}

// TaskBegun answers Begin. Admission is opaque to Chat. It is named also with an
// unproven answer, whenever the adapter knows which admission it tried to mark.
type TaskBegun struct {
	Answer    TaskAnswer
	Admission string
	// Late is set on an unproven answer that names no admission while the write
	// is still out. It then yields, once, the admission that write made, empty
	// when it made none or cannot say.
	Late <-chan string
}

// TaskTicket answers StartCancel. Ticket is opaque to Chat.
type TaskTicket struct {
	Answer TaskAnswer
	Ticket string
}

// TaskCancel is the end of a Cancel. Now is the thread's epoch at the time the
// result is written, and Result is TaskCancelled or TaskUnknown.
type TaskCancel struct {
	Turn   TaskTurn
	Ticket string
	Now    uint64
	Result turn.Write
}

// Tasks is what Chat asks of the registry of live tasks for one Route B turn.
// The calls of one thread arrive one at a time, in the order Chat decided them.
// Every call is bounded: it answers in finite time, as unreadable if it must,
// and as refused only when it will write nothing, also later.
// Chat does not cancel a call and makes no later one of the thread before it
// has answered.
// A Settle or FinishCancel refused with TASK_STATE_UNAVAILABLE was not stored
// and may be stored later: Chat keeps it and sends the same value again. Every
// other refusal of them is final, and an unreadable one is never sent again.
type Tasks interface {
	// Begin marks the thread's task running at the epoch, admitting the task
	// first when the thread has none, and names that admission.
	Begin(ctx context.Context, thread string, epoch uint64) TaskBegun
	// Launch puts a begun turn in flight. It is refused without a proven Begin.
	Launch(ctx context.Context, task TaskTurn) TaskAnswer
	// Settle ends the turn. Result is TaskIdle or TaskUnknown; a Cancel the
	// registry already recorded for the epoch stands over it.
	Settle(ctx context.Context, task TaskTurn, result turn.Write) TaskAnswer
	// StartCancel takes the ticket a Cancel needs before the page is touched. It
	// writes nothing.
	StartCancel(ctx context.Context, task TaskTurn) TaskTicket
	// FinishCancel writes what the Cancel of that ticket came to.
	FinishCancel(ctx context.Context, cancel TaskCancel) TaskAnswer
}
