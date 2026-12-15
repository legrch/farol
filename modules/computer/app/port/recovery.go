package port

// ConnectorLedger is the mutation ledger a closed connector slot's recovery is
// reserved on. ReleaseRecovery ends the reservation an Open took on it; the
// exact ledger the Close named stays the owner even if composition changes.
type ConnectorLedger interface {
	ReleaseRecovery()
}
