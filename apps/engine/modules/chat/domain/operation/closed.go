package operation

// OfflineDrained reports whether a decoded journal leaves no obligation for an
// offline update. The settled-result exception applies only to deep attempts.
func OfflineDrained(record Record, deep, allowSettled bool) bool {
	if record.Phase == Acknowledged {
		return true
	}
	if !deep || !allowSettled || record.Kind != Readonly || record.Phase != Retained || !record.HasResult {
		return false
	}
	result := record.Result
	if result.Attachments != 0 || result.Bytes != 0 || result.Cleanup != NoCleanup {
		return false
	}
	return result.State == Completed || result.State == FailedBeforeSubmit || result.State == NotAuthenticated
}
