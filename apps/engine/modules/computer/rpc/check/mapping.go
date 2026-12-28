package check

// optional is text as a field that the wire leaves out when it is empty.
func optional(text string) *string {
	if text == "" {
		return nil
	}
	return &text
}
