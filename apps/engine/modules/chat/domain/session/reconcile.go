package session

import (
	"errors"
	"slices"
	"strings"
)

const (
	unverified = "Unverified, no receipt exists: "
	folded     = "Completed earlier, carried from a previous checkpoint: "
	// foldedLimit bounds the description of a folded entry, in UTF-16 units.
	foldedLimit = 1024
)

// Facts are what the host's own record proves, independent of any summary.
type Facts struct {
	Receipts    []string
	CarriedWork []Evidence
	Unresolved  []Unresolved
}

// carriedEntries keeps one entry per item while that fits; otherwise it folds
// them into entries that keep the receipts, newest first, and what still does
// not fit is the oldest.
func carriedEntries(carried []Evidence, room int) []Evidence {
	if len(carried) <= room {
		return carried
	}
	var out []Evidence
	var refs, descriptions []string
	flush := func() {
		if len(refs) == 0 {
			return
		}
		out = append(out, Evidence{head(folded+strings.Join(descriptions, "; "), foldedLimit), refs})
		refs, descriptions = nil, nil
	}
	seen := map[string]bool{}
	for _, item := range carried {
		var fresh []string
		for _, ref := range item.EvidenceRefs {
			if !seen[ref] {
				fresh = append(fresh, ref)
			}
		}
		if len(fresh) == 0 {
			continue
		}
		if len(refs)+len(fresh) > referenceLimit {
			flush()
		}
		if len(out) == room {
			break
		}
		for _, ref := range fresh[:min(len(fresh), referenceLimit)] {
			seen[ref] = true
			refs = append(refs, ref)
		}
		descriptions = append(descriptions, item.Description)
	}
	if len(out) < room {
		flush()
	}
	return out
}

// questionsWith keeps the questions the summary asked and adds the claims it
// could not prove. A claim is never cut to fit: what cannot hold every one of
// them refuses the checkpoint.
func questionsWith(asked, unproven []string) ([]string, error) {
	claims := make([]string, 0, len(unproven))
	for _, description := range unproven {
		claim := unverified + description
		if units(claim) > textLimit {
			return nil, QuestionsOverflow
		}
		claims = append(claims, claim)
	}
	questions := slices.Clone(asked)
	room := listLimit - len(questions)
	if len(claims) <= room {
		return append(questions, claims...), nil
	}
	var shared string
	if room > 0 {
		shared = unverified + strings.Join(unproven[room-1:], "; ")
		claims = claims[:room-1]
	} else {
		var last string
		if n := len(questions); n > 0 {
			last, questions = questions[n-1], questions[:n-1]
		}
		shared = last + "\n" + unverified + strings.Join(unproven, "; ")
		claims = nil
	}
	if units(shared) > textLimit {
		return nil, QuestionsOverflow
	}
	return append(append(questions, claims...), shared), nil
}

// Reconcile lets the host's record override a summary: every call whose result
// never arrived stays unknown, completed work cites only receipts that exist,
// and earlier proven work stays cited. A claim whose every receipt is absent
// becomes a question, never completed work.
func Reconcile(content Content, facts Facts, maximum int) (Content, error) {
	receipts := map[string]bool{}
	for _, receipt := range facts.Receipts {
		receipts[receipt] = true
	}
	var completed []Evidence
	var unproven []string
	cited := map[string]bool{}
	for _, item := range content.CompletedWork {
		if len(item.EvidenceRefs) > 0 {
			var refs []string
			for _, ref := range item.EvidenceRefs {
				if receipts[ref] {
					refs = append(refs, ref)
				}
			}
			if len(refs) == 0 {
				unproven = append(unproven, item.Description)
				continue
			}
			item.EvidenceRefs = refs
		}
		for _, ref := range item.EvidenceRefs {
			cited[ref] = true
		}
		completed = append(completed, item)
	}
	questions, err := questionsWith(content.UnresolvedQuestions, unproven)
	if err != nil {
		return Content{}, err
	}
	var uncited []Evidence
	for _, item := range facts.CarriedWork {
		if !slices.ContainsFunc(item.EvidenceRefs, func(ref string) bool { return cited[ref] }) {
			uncited = append(uncited, item)
		}
	}
	carried := carriedEntries(uncited, max(0, listLimit-len(completed)))
	// Unknown outcomes are never dropped to make room, and no receipt retires
	// one: a tool's own output may name an operation that never ended.
	unknown := slices.Clone(content.UnknownOutcomes)
	known := map[string]bool{}
	for _, entry := range unknown {
		known[entry.OperationRef] = true
	}
	for _, entry := range facts.Unresolved {
		if !known[entry.OperationRef] {
			known[entry.OperationRef] = true
			unknown = append(unknown, entry)
		}
	}
	content.UnresolvedQuestions, content.UnknownOutcomes = questions, unknown
	// The byte budget is the last bound: carried work gives way, oldest first,
	// and nothing else is removed to fit it.
	for kept := len(carried); ; kept-- {
		content.CompletedWork = append(slices.Clip(completed), carried[:kept]...)
		reconciled, err := ValidateContent(content.Value(), maximum)
		if kept == 0 || !errors.Is(err, ContentOversized) {
			return reconciled, err
		}
	}
}
