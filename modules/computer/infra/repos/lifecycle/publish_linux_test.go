package lifecycle

import "testing"

func TestPublishNeverTakesATakenName(t *testing.T) { publishesOnce(t) }
