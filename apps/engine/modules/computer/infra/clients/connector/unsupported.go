//go:build !darwin && !linux

package connector

import (
	"github.com/legrch/farol/apps/engine/kernel/domain/failure"
	"github.com/legrch/farol/apps/engine/modules/computer/app/ports/client"
)

// Load is refused where no rule says where the engine publishes a launch file
// and who may read it.
func (Entry) Load(string) (client.MemberLaunch, error) {
	return client.MemberLaunch{}, failure.New(failure.Refused, codeLaunch)
}
