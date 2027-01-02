//go:build !darwin && !linux

package connector

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	clientport "github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Load is refused where no rule says where the engine publishes a launch file
// and who may read it.
func (Entry) Load(string) (clientport.MemberLaunch, error) {
	return clientport.MemberLaunch{}, failure.New(failure.Refused, codeLaunch)
}
