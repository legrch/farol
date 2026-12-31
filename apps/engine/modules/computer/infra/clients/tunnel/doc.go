// Package tunnel runs the tunnel-client of the secure connector: one process
// at most, in its own process group.
//
// The group's leader is not the client but an anchor, a small process of our
// own (Anchor) that ignores TERM and stays until it is killed. While the anchor
// is not reaped its group number cannot belong to anyone else, so the group can
// still be signalled after the client exited; a number read from a file is
// never signalled. The anchor kills its group when the pipe it was started with
// closes, so the tunnel does not outlive this process.
//
// A group is ended with TERM, a grace period and KILL, and counts as ended only
// when the system answers that it does not exist. Everything else stays
// unknown, and an unknown start or configuration forbids another one.
//
// A client of a backend that was killed may still run for a moment, so each
// client inherits a lock that the next start must take first.
//
// Before the client is run at all, its executable is verified against the
// selected digest. The key reaches it only as a file: reference.
package tunnel
