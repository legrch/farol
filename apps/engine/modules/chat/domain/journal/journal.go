// Package journal holds the values that Chat's lifecycle journal, its
// retirement and its publications are identified by.
package journal

import (
	"github.com/legrch/farol/apps/engine/modules/chat/domain/root"
)

// Scope is pinned by trusted boot, never a request-body incarnation.
// One fresh backend incarnation has exactly one owning journal writer.
type Scope struct {
	ProfileID, BackendGeneration string
}

// Root identifies the qualified physical profile root; it carries no path.
// Trusted boot pins this association before the live owner is constructed.
type Root = root.Identity

// Kind names the transition of one journal write. It is stored as written.
type Kind string

const (
	Admit               Kind = "admit"
	Enqueue             Kind = "enqueue"
	PromoteConversation Kind = "promote-conversation"
	Reserve             Kind = "reserve"
	Prepared            Kind = "prepared"
	Dispatch            Kind = "dispatch"
	SendSettled         Kind = "send-settled"
	Accept              Kind = "accept"
	AwaitOwner          Kind = "await-owner"
	Delta               Kind = "delta"
	Finish              Kind = "finish"
	Cancel              Kind = "cancel"
	Acknowledge         Kind = "acknowledge"
	Settle              Kind = "settle"
	Release             Kind = "release"

	// No program writes these; stored journals hold them.
	Resume          Kind = "resume"
	RequestComputer Kind = "request-computer"
	ResolveComputer Kind = "resolve-computer"
	SettlePrepared  Kind = "settle-prepared"
)

// Settles reports whether a frozen owner may still write this kind.
func (k Kind) Settles() bool {
	switch k {
	case Cancel, Finish, Accept, Delta, AwaitOwner, Acknowledge, Settle, Release:
		return true
	}
	return false
}
