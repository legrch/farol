// The one step every kernel lock holder shares: open this path without
// following links, with a shared or exclusive lock, without waiting.
//
// `openLock` and `openLockSync` answer a descriptor that holds the lock; a
// busy lock is an error with `code` EAGAIN and anything else is another
// error. A refused call leaves no descriptor open.
//
// This file is the substitution seam. The product is macOS and builds it as
// it stands. Tests on Linux resolve it to `linux.ts` (vitest.config.ts, and
// tests/support/linuxlock.mjs for plain Node children). Import this file,
// never an implementation, and never choose one at run time.
export * from "./darwin.ts";
