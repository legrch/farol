package recovery

// PreservedMutations bounds the owner mutation records one preserved-profile
// selection may name.
const PreservedMutations = 128

// PreservedSteps reports whether steps is a handoff chain length the preserved
// namespace inventory admits: an initial empty chain has no stage pairs, and a
// canonical chain at most 1024.
func PreservedSteps(steps int) bool { return steps >= 0 && steps <= 1024 }

// PreservedArchive reports whether name is an earlier preserved Chat archive
// of a profile root: "chat-retired-" followed by a lowercase UUID.
func PreservedArchive(name string) bool {
	if len(name) != 49 || name[:13] != "chat-retired-" {
		return false
	}
	for n, c := range name[13:] {
		if n == 8 || n == 13 || n == 18 || n == 23 {
			if c != '-' {
				return false
			}
			continue
		}
		if c < '0' || c > '9' {
			if c < 'a' || c > 'f' {
				return false
			}
		}
	}
	return true
}

// PreservedRoute is the selection policy a preserved Chat's history goes to.
type PreservedRoute uint8

const (
	// PreservedNonempty history, including unresolved results, goes to the
	// archive policy.
	PreservedNonempty PreservedRoute = iota + 1
	// PreservedRetiredEmpty history already recorded an empty retirement and
	// goes to its independently checked metadata selector.
	PreservedRetiredEmpty
	// PreservedConsumedEmpty history goes to the unchanged empty recovery
	// policy.
	PreservedConsumedEmpty
)

// PreservedHistory is the observed shape of a preserved Chat's history.
type PreservedHistory struct {
	WriteCount, TurnCount, PlanCount, ResultCount int
	ResultsUnresolved, RetirementPresent          bool
}

// Route selects the policy of the history: any write, turn, plan, result or
// unresolved result makes it nonempty; otherwise a recorded retirement makes
// it retired empty, and anything else is consumed empty.
func (h PreservedHistory) Route() PreservedRoute {
	if h.WriteCount != 0 || h.TurnCount != 0 || h.PlanCount != 0 || h.ResultCount != 0 || h.ResultsUnresolved {
		return PreservedNonempty
	}
	if h.RetirementPresent {
		return PreservedRetiredEmpty
	}
	return PreservedConsumedEmpty
}
