package reduction

import (
	"slices"

	"github.com/legrch/farol/apps/engine/modules/computer/domain/document"
	"github.com/legrch/farol/apps/engine/modules/computer/domain/settings"
)

// reduction is a change that was to take something away and is not known as
// saved.
type reduction struct {
	Reduction
	// owner says that the owner made it, and not a record of Farol: the mark
	// holds it past this engine.
	owner bool
}

// Holds are the reductions that are not known as saved, with who made each. The
// zero value holds nothing, and every method that changes them answers a new
// value.
type Holds struct {
	reductions []reduction
}

// Taken is what candidate takes away from before, which the caller knows to be
// something.
func Taken(before, candidate *document.Object) Reduction {
	taken := Reduction{Lowered: candidate}
	if TakenByChoice(before, candidate) {
		taken.Before = before
	}
	return taken
}

// With adds a reduction, once.
func (h Holds) With(taken Reduction, owner bool) Holds {
	out := slices.Clone(h.reductions)
	for i, asked := range out {
		if asked.Same(taken) {
			out[i].owner = asked.owner || owner
			return Holds{out}
		}
	}
	return Holds{append(out, reduction{taken, owner})}
}

// Owned reports that the mark is to hold this reduction of the owner.
func (h Holds) Owned(taken Reduction) bool {
	return slices.ContainsFunc(h.reductions, func(asked reduction) bool { return asked.owner && asked.Same(taken) })
}

// After ends every reduction that saved shows as made: it no longer grants what
// was to be taken away. One that is not known never ends so.
func (h Holds) After(saved *document.Object) Holds {
	return Holds{slices.DeleteFunc(slices.Clone(h.reductions), func(asked reduction) bool { return !asked.Takes(saved) })}
}

// Rebased are the reductions over next, which the owner's change makes of before.
// One that names what was taken stays as it is. Of any other, what it takes away
// from before stays taken, and what the change gives beside it is given.
func (h Holds) Rebased(before, next *document.Object) Holds {
	out := slices.Clone(h.reductions)
	for i, asked := range out {
		if asked.Lowered == nil || asked.Before != nil {
			continue
		}
		if lowered, err := (Reduction{
			Before:  before,
			Lowered: asked.Lowered,
		}).Over(next); err == nil {
			out[i].Lowered = lowered
		}
	}
	return Holds{out}
}

// Marked is what the mark is to hold now: the owner's reductions among these, and
// the one that is announced.
func (h Holds) Marked(announced *Reduction) HeldAccess {
	var held HeldAccess
	for _, one := range h.reductions {
		switch {
		case !one.owner:
		case one.Lowered == nil:
			held.Unknown = true
		default:
			held.Reductions = append(held.Reductions, one.Reduction)
		}
	}
	if announced != nil && !slices.ContainsFunc(held.Reductions, func(one Reduction) bool { return one.Same(*announced) }) {
		held.Reductions = append(held.Reductions, *announced)
	}
	return held
}

// None reports that there is no reduction.
func (h Holds) None() bool {
	return len(h.reductions) == 0
}

// Covered reports that publishing saved gives back nothing that a refused write
// was to take away.
func (h Holds) Covered(saved *document.Object) bool {
	return !slices.ContainsFunc(h.reductions, func(asked reduction) bool { return asked.Takes(saved) })
}

// AccessStays names the single folder whose access is still in the file.
type AccessStays struct {
	Allowed string
	Folder  string
}

// Same reports that both name the same, or that neither names anything.
func (a *AccessStays) Same(b *AccessStays) bool {
	return a == b || a != nil && b != nil && *a == *b
}

// Stays names the one folder whose access is still in saved, nil where that is
// not one grant of one folder.
func (h Holds) Stays(saved *document.Object) *AccessStays {
	var stays *AccessStays
	var id string
	for _, item := range h.reductions {
		if !item.Takes(saved) {
			continue
		}
		allowed, folder, label := item.Stays(saved)
		if allowed == "" || label == "" || id != "" && id != folder {
			return nil
		}
		if stays == nil || allowed == "folder" {
			stays = &AccessStays{allowed, label}
			id = folder
		}
	}
	return stays
}

// Lowers is what the owner's change is to take away from before, over a writer at
// this floor, nil where that is nothing of what he chose.
func Lowers(before *document.Object, change settings.Change, floor uint64) *Reduction {
	// Whether the connector stops is not known yet, and is no part of what the
	// change takes away.
	candidate, err := settings.Publication(before, change, settings.Write{
		Floor:     floor,
		Unstopped: true,
	})
	if err != nil || !TakenByChoice(before, candidate) {
		return nil
	}
	return &Reduction{
		Before:  before,
		Lowered: candidate,
	}
}
