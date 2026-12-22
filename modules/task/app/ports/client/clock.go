package client

import "time"

// Clock dates what is stored.
type Clock interface{ Now() time.Time }
