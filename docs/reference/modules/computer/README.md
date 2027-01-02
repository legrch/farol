# Computer module reference

- [Durable access](access.md)
- [Admission](admission.md)
- [Change of the authority](authority.md)
- [Connector contract](connector.md)
- [Context](context.md)
- [Workspace discovery](discovery.md)
- [Execution leases](leases.md)
- [Local Claude](claude.md)
- [Folder commands](folder.md)
- [Operations log](../../operations-log.md)
- [Migration map](migration.md)
- [Workspace mutation](mutation.md)
- [Search](search.md)
- [Settings rules](settings.md)
- [Process infrastructure](infra/process.md)
- [Mutation repository](infra/repos/mutation.md)

## Starting the engine

### Hosting an engine without a desktop

`farol run --state-directory <path> [--home <path>] [--connect [--tunnel-client
<path>]]` hosts an engine on macOS and Linux. It starts this same binary with
`serve` as a child, as the desktop starts one: a fresh session, owner
`owner-desktop`, and the Computer the profile records. The state directory is
absolute, clean and already there; `--home` is the user's home directory where not
given.

Without `--connect` it only keeps the engine's lifecycle. With it, the host also
starts the connector that the profile has saved, so the tools serve with no
desktop. It asks for what the desktop's launch asks for, once and in its order:

1. the task registry, the recovery of the tasks' contexts, the saved settings and
   [whether a key is saved](connector.md);
2. the facts of its host, which open the engine's admission;
3. one start, of kind `launch`: the engine first withdraws the check of each
   approved folder that [is gone](folder.md), and starts nothing where that is not
   settled.

The folders, the tunnel and its key are those the owner saved earlier: there is no
control channel yet, so nothing can be approved or changed here.

- `--tunnel-client` names the tunnel client by an absolute path, for a machine
  without the saved one. The host gives the engine the file behind the path and
  its digest. As for the client a new desktop app carries, the engine checks its
  version and flags and saves it as the profile's client.
- A connector that does not start ends the engine in order, and the host leaves
  with the start's code: `CONNECTOR_CONFIGURE_FAILED` where nothing is saved,
  `TUNNEL_CLIENT_EXECUTABLE_UNSAFE` where the client is missing.
- One that is lost later is the engine's to recover, by the rule of
  [the connector](connector.md); the host asks for no second start. It does not yet
  say that one was lost for good: it keeps the engine until it is told to end.

What the host says and how it ends:

- Once the engine serves, and with `--connect` once the connector runs, stdout
  takes one line and nothing else:
  `{"schema":1,"status":"serving","profileId":"…","buildId":"…"}`. A start has no
  time limit of its own.
- stderr carries the engine's own diagnostics, and on a failure one line
  `farol run: <CODE>`.
- SIGINT or SIGTERM ends it in order, as the desktop's Quit does: with `--connect`
  the word that the host quits and the connector's stop (8 s, and 2 s for the
  answer), then the closing flush of the operations log (1 s), `core.fresh.close`
  (16 s), the end of the engine's input and its exit (5 s, then it is killed). The
  same signal again ends the host at once; the engine leaves as its input ends.
  Before the engine serves there is no close, only the end of its input.
- Exit 0 is an orderly end. Exit 2 is `RUN_ARGUMENTS_INVALID`. Exit 1 is a refused
  start, with the engine's code where it gave one (else `RUN_START_REFUSED` or
  `RUN_ENGINE_ENDED`, and `RUN_ENGINE_NOT_STARTED` where no process started);
  `RUN_ENGINE_ENDED` for an engine that left by itself, which is not started again;
  `RUN_END_UNCONFIRMED` for an end that is not confirmed, the connector's stop
  included; and `RUN_OUTPUT_UNWRITTEN` where nobody reads stdout.

### Serving

`farol serve --state-directory <path> --owner <id> --home <path>` starts an
engine without a desktop. The engine prepares, names and opens the native profile
at `<path>/go-core` itself; the rule is `pkg/profile`
([`open.go`](../../../../pkg/profile/open.go)). The state directory is an
existing directory of mode 0700, owned by the user and reached without a link.

- The Computer is the one `--computer <id>`, the profile's marker and the saved
  settings (`config.json`) name. All that name one must agree. Where none does,
  a new one is a version 4 UUID, given or made. A settings document that cannot
  be read, is invalid or is of a newer schema refuses the start.
- The flags, the Computer, HOME and a newer build's profile are checked before
  anything is made: such a refusal leaves the state directory as it was.
- A profile is created while no engine has served it. Once it has its Access
  Store it is only opened, and a lost store is never made again.
- A version 1 profile stays readable and gets no mutation storage. The hello
  says `profileMutations` where the profile takes mutations.
- `--host-lifetime` and `--child-launch` name the host. Without them there is no
  guarded workspace mutation and no Shell. The settings document is written all
  the same: the engine makes `config.json` when settings are first served, takes
  ordinary changes of it, and migrates an older one.
- A later start of the same profile says how to follow the earlier engine:
  `--startup-mode fresh` begins a new session, and
  `--previous-host-drain-confirmed` says that its host left nothing running. A
  plain start over a journal an earlier engine left is refused.
- A start that is refused is answered to the handshake with its code:
  `native_profile_storage_invalid`, `FAROL_PROFILE_NEWER_THAN_BUILD`,
  `PROFILE_BINDING_INVALID` (an argument), `PROFILE_PATH_REFUSED`, or the errno
  name of a disk that takes no write. A first frame that is no handshake is
  refused as any served connection refuses it. A caller that does not know the
  profile ID greets with `unstated` and reads it from the answer.

`farol serve --check-settings <path>` checks the saved settings of a state
directory and takes no other flag. It answers one handshake, for the profile
`settings-check`, and serves no native profile
([startup recovery](../../../startup-recovery.md)).
One-shot commands over a profile (recovery, slot and helper commands) still name
it with `--profile`, `--profile-root`, `--profile-device` and `--profile-inode`.

The application names what a digest or a size means and its adapter encodes the
bytes: `infra/clients/digest` digests the receipts a slot discloses and the
receipt of a close, `infra/clients/filesystem` binds a read diagnostic and measures a
mutation request. `infra/clients/audit` measures the audit details of a command,
which `domain/output` holds against its entry limit.

`inbound/peers/publication` is the one value per root through which a neighbor
checks the current publication: `WithCurrent` runs one inspection under the
root's fence and state gates, and `Identity` names the backend context and owner
the root was built for. The inspection also gets `ExpiresAt`, the end of the
latest acknowledged approval, renewed or published. It grants nothing. Task reads it through
[its peer](../task/inbound/peers/currentsource.md). `execution.Holder` of the execution capability keeps
the workspace route that an admission installed, under the same state gate.

The unselected source-bound managed Git push transport (`infra/git`,
`domain/egress` and `app/port/egress`) never had a production composition and
was removed on 2026-11-13. Farol uses the Git installed on the Mac through the
ordinary scoped Shell; the transport source remains in Git history (PR #45).

The operations log has one owner per launch: `domain/audit` holds its admission,
retention and terminal rules, `domain/verdict` how an operation ended and the
code that says so, `infra/repos/audit` its files,
`app/capabilities/audit` the log and its state, and `app/capabilities/operations`
the log as one running backend serves it: the bound of every call, the
observation of process ends and the order of a close. `inbound/rpc/audit` serves its
methods over `api/proto/computer/v1/audit.proto`, once to the desktop and once
to the process attached to a connector slot. The core's own writes are synchronized before they
are answered; recording never fails the operation it records. No log call waits
longer than ten seconds for its answer, and the core writes its own `hub.stop`:
the start at Desktop's closing flush, the end after its other owners closed.
