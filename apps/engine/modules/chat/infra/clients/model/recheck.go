package model

// Recheck is RecheckBrowser of this capture against its own capture and source.
func (c BrowserCapture) Recheck(nowMillis uint64) error {
	return RecheckBrowser(c, c.capture, c.source, nowMillis)
}
