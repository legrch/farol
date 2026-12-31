package exchange

// Disconnect is the end of the pipe to the desktop. Every wait for the page ends
// now, not at its deadline, and no later command is queued. It settles nothing:
// each owner treats the call as one that was not answered. It cannot be
// reversed.
func (b *Client) Disconnect() {
	b.ending.Lock()
	defer b.ending.Unlock()
	b.end()
}
