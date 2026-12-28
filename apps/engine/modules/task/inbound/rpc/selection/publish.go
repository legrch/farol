package selection

import "github.com/legrch/farol/pkg/socket"

// Published is the read of the selected turn, which a connector's socket may serve
// alone.
func Published() socket.Published { return socket.Published{method: nil} }
