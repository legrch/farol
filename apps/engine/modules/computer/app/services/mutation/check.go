package mutation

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

func (Write) operation() {}

func (Edit) operation() {}

func (Remove) operation() {}

func cloneHash(v *string) *string {
	if v == nil {
		return nil
	}
	copy := *v
	return &copy
}
