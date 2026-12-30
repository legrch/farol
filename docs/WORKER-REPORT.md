# PR 825 corrections

Reviewed head `04cb98e8f`. Fetched origin/main `8b0c27f1af03b1816da892a1ff691999d4c4c681` (4 incoming, 2 outgoing). All checks requested nice 10 and GOFLAGS=-p=2. The sandbox refused setpriority, so commands run at inherited priority.

## 0. Prepared observation

Both owner and connector peer tests failed with COMPUTER_MUTATION_OPERATION_NOT_FOUND (exit 1). Split lookup from reconciliation. The tests passed (exit 0) with an empty read followed by peer completion and no extra effects. Remaining findings 1 through 5 and final checks.

## 1. Retained errors

TestAttemptSnapshotsClassifiedFailure failed on input and output aliasing (exit 1). Copy classified failures on retention and disclosure. Both attempt tests passed including sentinel identity (exit 0). Remaining findings 2 through 5 and final checks.

## 2. Owner cancellation

First gate fixture panicked on a second lock (exit 1). Made its signal one-shot. The two tests then exposed one unwanted read and store unavailable on a cancelled load (exit 1). Checked cancellation after lookup and load. Both tests passed (exit 0). Remaining findings 3 through 5 and final checks.

## 3. Pinned version

Recorded the hash at sizing, digest and admission. Substituting the changed version only at Digest failed TestMutatePinsVersionBeforeAdmission (exit 1). Restored execution.go and the test passed (exit 0). Remaining findings 4 and 5 and final checks.

## 4. Same-path selection

Pinned the fake clock to the saved verification time and asserted the generation advanced alone. Dropping generation from StillOf failed the chosen-again row (exit 1). Restored the comparison and the test passed (exit 0). Remaining finding 5 and final checks.

## 5. Document isolation

Replaced keep with an owner rename and checked the save, returned document, stored bytes and next snapshot. Skipping commit failed the save assertion (exit 1). Restored change.go and the test passed (exit 0). All six fixes complete. Final checks follow.

## Verification

- gofmt on nine changed Go files exited 0.
- `go test -race ./apps/engine/modules/computer/domain/folder` exited 0.
- `go test -race ./apps/engine/modules/computer/app/services/mutation` exited 0.
- `go test -race ./apps/engine/modules/computer/app/services/settings` exited 0.
- `go test -race ./tests/integration/folder` exited 0.
- `go test -race ./tests/integration/settings` exited 0.
- `env GOOS=darwin go vet ./...` exited 0.
- `env GOOS=linux go vet ./...` exited 0.

Removed a redundant nil guard after the empty-load return and made fake timestamp parsing fail explicitly. Repeated the affected packages and gates.

- gofmt on nine changed Go files exited 0.
- `go test -race ./apps/engine/modules/computer/domain/folder` exited 0.
- `go test -race ./apps/engine/modules/computer/app/services/mutation` exited 0.
- `go test -race ./apps/engine/modules/computer/app/services/settings` exited 0.
- `go test -race ./tests/integration/folder` exited 0.
- `go test -race ./tests/integration/settings` exited 0.
- `env GOOS=darwin go vet ./...` exited 0.
- `env GOOS=linux go vet ./...` exited 0.
- `npx vitest run tests/architecture --maxWorkers=2` exited 0.
- `npx vitest run tests/unit/release-vocabulary.test.mjs --maxWorkers=2` exited 0.
- `npm run format:check` exited 1. See failures below.
- `npm run docs:check` exited 1. See failures below.
- `npm run typecheck` exited 0.
- `task disk:status` exited 0.

## Check failures and recovery

The first format check flagged only the unformatted report (exit 1). The first docs check rejected the report in the repository root (exit 1). Moved it under docs and formatted it. The second format check (exit 1) caught a missing blank line before the appended verification results. Formatted the completed report again.

- `npx prettier --write docs/WORKER-REPORT.md` exited 0.
- `npm run architecture` exited 0.
- `npm run format:check` exited 1. See failures below.
- `npm run docs:check` exited 0.
- `git diff --check` exited 0.

Final format:check, docs:check and disk:status each exited 0. No checks remain.

## Handoff

All six changes are ready for Lead review. No remaining implementation steps. The report is local to this worktree. No commit, push, application launch or profile access.
