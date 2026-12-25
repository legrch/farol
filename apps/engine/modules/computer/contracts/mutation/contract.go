// Package mutation publishes independent in-process mutation contracts.
// Core owns wire parsing; root composition selects the admitted execution lease.
package mutation

import (
	mutationsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/mutation"
)

type Operation interface{ operation() }
type Write struct {
	RelativePath, Content string
	ExpectedSHA256        *string
}
type TextEdit struct{ OldText, NewText string }
type Edit struct {
	RelativePath   string
	Edits          []TextEdit
	ExpectedSHA256 string
}
type Remove struct{ RelativePath, ExpectedSHA256 string }

func (Write) operation()  {}
func (Edit) operation()   {}
func (Remove) operation() {}

type Failure struct{ Code, Source, Retry string }

func (f *Failure) Error() string { return f.Code + " (" + f.Source + ")" }
func cloneHash(v *string) *string {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}
func toAppOperation(operation Operation) mutationsvc.Operation {
	switch v := operation.(type) {
	case Write:
		return mutationsvc.Write{RelativePath: v.RelativePath, Content: v.Content, ExpectedSHA256: cloneHash(v.ExpectedSHA256)}
	case Edit:
		edits := make([]mutationsvc.TextEdit, 0, len(v.Edits))
		for _, e := range v.Edits {
			edits = append(edits, mutationsvc.TextEdit{OldText: e.OldText, NewText: e.NewText})
		}
		return mutationsvc.Edit{RelativePath: v.RelativePath, Edits: edits, ExpectedSHA256: v.ExpectedSHA256}
	case Remove:
		return mutationsvc.Remove{RelativePath: v.RelativePath, ExpectedSHA256: v.ExpectedSHA256}
	}
	return nil
}
