package container

import (
	processsvc "github.com/legrch/farol/apps/engine/modules/computer/app/services/process"
)

// Snapshot before releasing a controlled child so the wait cannot contend with
// the publisher's out-of-gate checks after completion or an original cancel ACK.
func processCollectionDone(s *computerConnector, operation string) <-chan struct{} {
	s.mutations().fixture().Gate().Lock()
	done := processsvc.Inspect(s.mutations().fixture().Records()[operation].Process).CollectionDone
	s.mutations().fixture().Gate().Unlock()
	return done
}
