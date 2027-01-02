package identity

// OperationID bounds the wire identifier to the bytes an adapter can echo.
func OperationID(value string) bool {
	return len(value) <= 120 && ValidID(value)
}
