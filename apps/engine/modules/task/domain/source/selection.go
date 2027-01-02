package source

import (
	"regexp"

	"github.com/legrch/farol/apps/engine/kernel/domain/digest"
)

// Selection is the complete saved model binding, never authority.
type Selection struct {
	Harness      string
	ModelAlias   string
	Model        string
	ConfigSHA256 string
	Effort       *string
}

var modelAliasPattern = regexp.MustCompile(`^[a-z][a-z0-9]*(?:[-_.][a-z0-9]+)*$`)
var modelPattern = regexp.MustCompile(`^[A-Za-z0-9_./-]+$`)
var effortPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,40}$`)

// Valid reports a Codex binding in the saved form. An absent one is not.
func (s *Selection) Valid() bool {
	return s != nil && s.Harness == "codex" && len(s.ModelAlias) <= 80 && modelAliasPattern.MatchString(s.ModelAlias) && len(s.Model) <= 120 && modelPattern.MatchString(s.Model) && digest.Valid(s.ConfigSHA256) && (s.Effort == nil || effortPattern.MatchString(*s.Effort))
}
