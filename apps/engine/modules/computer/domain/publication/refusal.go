package publication

import (
	"github.com/legrch/farol/apps/engine/modules/computer/domain"
)

// Unknown is the outcome of a publication whose Store effect may have
// happened, as composition gives it to the owner of the publication.
func Unknown() error { return domain.ErrPublicationUnknown }
