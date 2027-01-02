// Package profile qualifies the root of the selected profile for Chat's readers.
package profile

import (
	clientport "github.com/legrch/farol/apps/engine/modules/chat/app/ports/client"
	"github.com/legrch/farol/pkg/profile"
)

// Client asks the profile that this run qualified.
type Client struct {
	Qualified *profile.Qualified
}

var _ clientport.ProfileRoot = Client{}
