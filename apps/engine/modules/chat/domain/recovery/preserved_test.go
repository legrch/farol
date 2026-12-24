package recovery

import (
	"strings"
	"testing"
)

func TestPreservedStepsAdmitsAnEmptyChainUpTo1024Pairs(t *testing.T) {
	for steps, want := range map[int]bool{-1: false, 0: true, 1: true, 1024: true, 1025: false} {
		if got := PreservedSteps(steps); got != want {
			t.Errorf("PreservedSteps(%d) = %v", steps, got)
		}
	}
}

func TestPreservedArchiveNamesOnlyALowercaseUUIDArchive(t *testing.T) {
	const valid = "chat-retired-835a913b-bc20-42c6-bf56-9b83852cde3c"
	for name, want := range map[string]bool{
		valid:                       true,
		strings.ToUpper(valid[13:]): false,
		"chat-retired-835A913B-bc20-42c6-bf56-9b83852cde3c":  false,
		"chat-retired-835a913b-bc20-42c6-bf56-9b83852cde3":   false,
		"chat-retired-835a913b-bc20-42c6-bf56-9b83852cde3cc": false,
		"chat-retired-835a913b_bc20-42c6-bf56-9b83852cde3c":  false,
		"chat-retired-835a913bbbc20-42c6-bf56-9b83852cde3c":  false,
		"chat-retired--835a913b-bc20-42c6-bf56-9b83852cde3":  false,
		"chat-retired-835a913g-bc20-42c6-bf56-9b83852cde3c":  false,
		"chat-retired-835a913b-bc20-42c6-bf56-9b83852cde3é":  false,
		"chat-archive-835a913b-bc20-42c6-bf56-9b83852cde3c":  false,
		"chat":         false,
		"profile.json": false,
		"":             false,
	} {
		if got := PreservedArchive(name); got != want {
			t.Errorf("PreservedArchive(%q) = %v", name, got)
		}
	}
}

func TestPreservedHistoryRoutesEachShapeToItsPolicy(t *testing.T) {
	for name, c := range map[string]struct {
		h    PreservedHistory
		want PreservedRoute
	}{
		"consumed empty":           {PreservedHistory{}, PreservedConsumedEmpty},
		"retired empty":            {PreservedHistory{RetirementPresent: true}, PreservedRetiredEmpty},
		"writes":                   {PreservedHistory{WriteCount: 1}, PreservedNonempty},
		"turns":                    {PreservedHistory{TurnCount: 1}, PreservedNonempty},
		"plans":                    {PreservedHistory{PlanCount: 1}, PreservedNonempty},
		"results":                  {PreservedHistory{ResultCount: 1}, PreservedNonempty},
		"unresolved":               {PreservedHistory{ResultsUnresolved: true}, PreservedNonempty},
		"retired with writes":      {PreservedHistory{WriteCount: 1, RetirementPresent: true}, PreservedNonempty},
		"retired with unresolved":  {PreservedHistory{ResultsUnresolved: true, RetirementPresent: true}, PreservedNonempty},
		"negative counts nonempty": {PreservedHistory{TurnCount: -1}, PreservedNonempty},
	} {
		if got := c.h.Route(); got != c.want {
			t.Errorf("%s: Route() = %d, want %d", name, got, c.want)
		}
	}
}
