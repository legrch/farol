# Task Chat owner identity peer

`Origin` reads who the live Chat owner is at the time of a handoff: its profile,
backend generation and owner ID, as `codex.ProfileOrigin`. It asks the published
backend on every call and caches nothing.

It grants no authority, reads no journal and calls no provider.
