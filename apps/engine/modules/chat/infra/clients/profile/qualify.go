package profile

// Qualify drops the roots: a reader only asks whether they still hold.
func (c Client) Qualify() error {
	_, _, err := c.Qualified.Roots()
	return err
}
