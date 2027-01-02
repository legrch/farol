package process

// AuditExcerpt is one filtered field of a process audit.
type AuditExcerpt struct {
	State  string
	Reason string
	Text   string
}

// AuditDetails are the filtered command and streams of one finished process.
type AuditDetails struct {
	Command AuditExcerpt
	Stdout  AuditExcerpt
	Stderr  AuditExcerpt
}
