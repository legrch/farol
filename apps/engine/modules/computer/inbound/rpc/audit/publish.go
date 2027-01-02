package audit

import "github.com/legrch/farol/pkg/socket"

// Published are the log's methods a connector's socket may serve: the attached
// process writes its own entries and looks one up, and never reads the log.
func Published() socket.Published {
	return socket.Published{
		"operation.log.append": nil,
		"operation.log.labels": nil,
		"operation.log.lookup": nil,
		"operation.log.flush":  nil,
	}
}
