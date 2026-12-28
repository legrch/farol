# Installed release package verification

The producer CLI and the installed updater share `tooling/verify-package-content.mjs`.
The CLI retains its checkout version, source resource manifest, and canonical
candidate path checks. An exact `-owner.beta.N` package version selects the
GitHub owner beta policy; historical preview versions retain their original
policy. Installed verification instead takes exact version,
build version, and channel from the accepted GitHub release manifest. The
artifact's recorded path is ignored there because extraction has a new private
root. For the current schema 6 package, the extracted `artifact.json` must sit
beside `Farol.app` in the ZIP. Historical schema 5 packages used
`Farol.app`; the branded installed updater refuses that older
layout. The old installed updater cannot consume the schema 6 layout. Use the
explicit [closed product cutover](product-cutover.md) to establish the branded
baseline instead of renaming or replacing an old release archive.

The producer must bundle `tooling/verify-package-standalone.mjs` and its
imports into one trusted installed resource. It also builds and attests the
native Go extractor from `resources/native/go/cmd/update-archive`, including
its compiler, source and dependency identities. The packaged executable keeps
the resource filename `update-archive.py` for update compatibility; the engine
(`infra/native/verification`) pins that executable by its digest and executes it
directly, without Python. `resources/native/update_archive.py` remains a
historical parity-test oracle, not the installed extractor.

The engine takes the bundled verifier and the Electron executable from the
execution image of the running installation and runs the trusted verifier entry
in Node mode. The extracted app is never executed for verification. In Go-aware
builds the install/swap helpers are the attested Go entries; see
[runtime dependencies](development/runtime-dependencies.md) for the remaining
legacy/dev Python paths.

The engine rehashes the actual regular archive, checks its exact size, extracts
it into a disposable directory, and has the verifier measure the whole app tree
digest plus embedded source, build, bundle, version, signing, and pinned runtime
identity, including `buildVersion`. On rejection, the disposable extraction is
removed. A successful extraction is discarded after use; after a restart the
private archive is verified again rather than trusted by a saved path. The
desktop has no verifier of its own.
Each extraction carries a `lease.json` naming its owner process and extractor
children, so a launch after a crash can reclaim it; see
[Extraction leases and startup reclaim](installed-update-runtime.md#extraction-leases-and-startup-reclaim).

Residual risk: an extractor child that its dead owner started but had not yet
listed in the lease survives its owner, because its own 600 s timeout belonged
to the owner. Reclaim never infers that such a child ended from elapsed time, so
an entry whose lease is left in `spawning` is never removed, however old, and
the update stays fenced until that extraction is removed by hand. Only a lease
that names every child it spawned, each proven ended, authorizes removal. The
same judgment covers the extraction wherever it sits: in the update root, in a
download stage, or in the `.removing` tombstone a stage is renamed to while it
is removed. The verifier itself still tolerates one existing extraction, so the
fence is the caller's: startup recovery of a Ready update verifies it only when
the reclaim kept no extraction, with or without a cleanup marker (see
[Ready recovery and a kept extraction](installed-update-runtime.md#extraction-leases-and-startup-reclaim)).

The focused tests use synthetic ZIPs and mock package claims. They do not
prove a real package, installed N-to-N+1 update, or Gatekeeper behavior.
