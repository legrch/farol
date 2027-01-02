package boundary

// oneBoundary is a single instance, which shares its readings with no other.
func oneBoundary() Boundary {
	boundary, _ := NativeBoundaries()
	return boundary()
}
