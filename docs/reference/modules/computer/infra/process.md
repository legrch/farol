# Selected process ownership

## Current product composition

The effective connector grant selects one producer. Both modes use the same
operation ID admission, reservation, child owner, 4 MiB output limit and terminal
journal. A failed preparation never changes mode. A missing start answer or
unknown settlement never authorizes replay. A restart can read a published
result under fresh authority. It cannot restore control from a PID.

The connector-open answer carries the participant's sealed `commands` level.
Both MCP registries list one form of Start and Read in every mode and use that
level at `tools/call`. A Full start takes `access: "full"` and forbids `write`.
A Workspace start requires an explicit boolean `write`, a workspace and a
workspace-relative directory, and takes `access: "workspace"` or none; the
registry removes it, so the internal wire is unchanged. The start wire
preserves which fields were present. The engine compares them with the slot
before admission. A call in the other mode's form returns
`PROCESS_ACCESS_MISMATCH` with the mode in force and its form. It consumes no
operation ID and records no attempt. In the Go registry, a start under an
operation ID that the connection already sent answers `unknown` instead, and
without Workspace only or Full access every start is refused with
`AUTHORITY_COMMAND_DENIED`.

### Full commands

Full requires the shared writer and explicit Full authority on both the
participant and the current approval. It works without a verified workspace
or a restricted shell selection. The window offers Full access in the Commands
selector alongside Off and Workspace only. Full requires explicit confirmation.
Saving Off also prevents an earlier pending grant from restoring access.
It requests termination of running commands. Detached processes may continue.
This source behavior does not establish installed qualification.

The engine looks up the account by UID with `dscacheutil` on macOS and
`getent passwd` on Linux. It runs the recorded shell with `-l -c`, using
account identity and home, the inherited environment without private transport
variables, and normal login startup files. An omitted `workspaceId` selects
home as the base for `relativeCwd`. A named folder selects its approved path.
Full accepts an absolute directory or a relative path outside that base.
The input takes 1 to 4096 UTF-8 bytes without NUL. The filesystem traverses
the original components, including links before `..`. The engine checks that
the resolved path names the same directory and seals that path. OS
permissions apply to files and network. Full uses neither tool pins nor the
restricted filesystem and network policies.

The Full seal always records a write and carries no physical workspace witness.
The reservation and the watchdog order derive their digest from the same
frozen command, including when standard input is empty. A watchdog start
that establishes no process returns a classified failure and keeps the
reservation consumed. Only a real process handle gets a waiter. An ambiguous
start remains unknown.

The engine sends one `prepare-full` order to its own watchdog. Its deadline is
at most 12 hours from admission, capped by approval expiry. A fresh observation
lease checks current Full authority before releasing output. The original
child watcher requests a stop on withdrawal. The watchdog ends the group it
owns. Detached descendants remain unverified. Terminal activity records the
mode and omits Full command and stream excerpts.

The desktop owner can list Full commands with `computer.owner.list` and stop
one by its original operation ID with `computer.owner.stop`. Both calls use
the host pipe across connector sessions. The engine keeps a filtered command
line of up to 400 characters and the prepared working directory in memory
for the owner. The command line goes to neither the audit, the log nor the
journal. The list adds nothing to the journal, whose reservation already keeps
the prepared directory of every command.
Confirmed group cleanup clears them when the engine releases the output.
A stop request alone leaves the command visible until publication and cleanup
are confirmed.

### Restricted commands

The packaged desktop host conditionally registers the root-scoped Shell producer
through `apps/engine/modules/computer/infra/clients/shell` and `apps/engine/boot/container/settings.go`. It requires compiled
support, resource/runtime qualification and mutation-capable profile storage.
Version-1 profiles retain their readable Go route without Shell or migration;
source Dev also retains the File route because it has no protected app bundle.
Package attestation failures still refuse startup rather than selecting a fallback.
The normal producer uses `RootScopedGit` under the captured `approved-roots-v1`
policy; it does not activate the separate `QualifiedGitRead` selection below.

The selected workspace's `GitHistoryApproved` enables `UserGitSettings` in the
existing Seatbelt selection. It adds read-only literals for `~/.gitconfig` and
`~/.config/git/{config,ignore,attributes}`, with parent metadata only. It adds no
HOME/directory read grant, write grant or host file lock. Without approval,
`GIT_CONFIG_GLOBAL=/dev/null` and XDG points at the operation's existing scratch;
project configuration and hooks retain their scoped behavior. The approval is
validated again by the compiler and included in the confinement digest. Native
synthetic-HOME tests cover both choices, exact reads, denied writes and denied
neighboring files; they do not qualify an owner's actual Git configuration.

The timeout-attribution checkpoint `65d500985b091edceb7421cfb3bbd830cb736858`
changes `process.go`, which is one of the independently pinned compiler inputs in
`tooling/shell-platform.json`. Its portable Go regressions alone did not requalify
the native platform, so the old pin refused it with `SHELL_SUPPORT_INPUT_CHANGED`.
Platform record `…-metadata-v11` requalifies it: on macOS 27.0.1 build `26A434`
(arm64), the native suite (`go test -tags farol_native_process`) passed against
the exact source, including the watchdog cancellation and transport tests with
`FAROL_TEST_WATCHDOG_NODE` pointing at the approved Node 24.20.0. It excluded only
`TestNativeSeatbeltCredentialAliases`, the documented failing legacy-policy
hardlink gate, which stays unqualified. `process.go` was the only drifted pinned
input. A pin refreshed from source measurements without such a native run is
allowed only under an id that begins with `NOT-QUALIFIED`, which no release accepts
([the last section](#the-watchdog-as-a-mode-of-the-engines-executable)).

Platform record `macos-26A434-arm64-installed-runtime-v16` binds the protected
Computer state deny to the original Shell selection. On macOS 27.0.1 build
`26A434` arm64, the native process suite passed with the documented legacy
credential-alias exclusion; the native root-scoped state test also verified
read, write, execution, APFS aliases and ancestor renames. Separate native
boot tests exercised Shell and Quit/reopen. This does not establish package,
installed, live-provider or descendant-cleanup qualification. The current
system-volume policy also refuses a protected profile on another volume.

Platform record `macos-26A434-arm64-installed-runtime-v17` additionally binds
the installed-runtime ACL checks at source `5f626eee`. On macOS build `26A434`
arm64, the native process suite passed with the same documented credential-alias
exclusion; the ACL matrix, protected-state test, installed Git hook journey,
and fresh Shell Quit/reopen fixture also passed. This is native candidate
evidence, not package, installed, live-provider or descendant-cleanup acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v18` adds the pinned
system `/bin/rm` image. macOS ships it with two hard links; only this fixed
root-owned path admits exactly two links. All other multi-link images remain
refused. Qualification and dispatch still verify content, protected parents,
owner, modes, named inode and the original link count. The native process suite
passed on build `26A434` arm64 with the same documented legacy credential-alias
exclusion. The fresh Shell fixture passed across two ordinary Quit/reopen
lifetimes, removed its own workspace file, and confirmed that a sibling outside
the workspace remained unchanged. These are disposable native witnesses,
not installed application or live-provider acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v19` adds pinned `/usr/bin/dirname`, `/bin/pwd` and `/usr/bin/readlink` for bounded launcher compatibility. On macOS build `26A434` arm64, `/usr/bin/readlink` and `/usr/bin/stat` are two names for one root-owned image; the fixed readlink pathname alone admits exactly two links under the same content, ownership and identity checks. A disposable native compiler fixture observes the previous seven-image policy refuse a Brain-like launcher, and the ten-image policy run both its direct and symlink entrypoints; the stat alias remains refused. Separate native scope tests cover workspace, write and network denial. These witnesses do not establish public MCP, installed or live Sync acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v22` requalifies the 13
compiler inputs changed by `8d97cf00` to carry classified native refusal reasons
out of the native adapter. On 2026-11-12 at approximately 15:08 UTC, the Lead ran
`go test -count=1 -v -tags farol_native_process -skip 'TestNativeSeatbeltCredentialAliases' ./apps/engine/modules/computer/infra/clients/process/`
outside the sandbox against clean source `8130facf46a82e6ff0cf6427dac39b1db530cc1e`
on macOS 27.0.1 build `26A434` arm64, using the module-cache Go 1.26.2 toolchain
with `GOTOOLCHAIN=local` and `FAROL_TEST_WATCHDOG_NODE` pointing at approved Node
24.20.0. The suite passed: 250 tests PASS and one SKIP (`TestNativeDrainLeafHelper`,
the helper entrypoint skipped by design outside a child invocation). Only the
same documented legacy credential-alias test was excluded. This is native source
evidence, not package, installed, live-provider or descendant-cleanup acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v23` requalifies
`measurement.go` after the review fix that keeps Git/Python runtime resource
recheck failures classified as `runtime_integrity` instead of
`executable_integrity`. The Lead ran the same native command outside the sandbox
on 2026-11-12 against the exact changed bytes later committed as `56597d57`,
on macOS 27.0.1 build `26A434` arm64 with the module-cache Go 1.26.2 toolchain
and approved Node 24.20.0. It passed: 251 tests PASS and one SKIP
(`TestNativeDrainLeafHelper`), with only the documented legacy credential-alias
test excluded. The same acceptance limits apply.

Platform record `macos-26A434-arm64-installed-runtime-v24` records the toolchain
move to Go 1.27.3; the compiler inputs are unchanged from v23. On 2026-11-14 the
Lead ran the same native command outside the sandbox against clean source
`1f29e4c8d048aea8f3c78b13e7aa5e5bdf0dd0cb` on macOS 27.0.1 build `26A434` arm64
with Go 1.27.3, `GOTOOLCHAIN=local` and approved Node 24.20.0. It passed: 251
tests PASS and one SKIP (`TestNativeDrainLeafHelper`), with only the documented
legacy credential-alias test excluded. The same acceptance limits apply.

Platform record `macos-26A434-arm64-installed-runtime-v25` requalifies X2 held-role removal and C6 in-package file renames, fallback consolidation and plain test folds on 2026-11-14, following v24. On macOS build `26A434` arm64, Go 1.27.3 with `GOTOOLCHAIN=local` and approved Node 24.20.0, the Lead ran `go test -count=1 -v -tags farol_native_process -skip TestNativeSeatbeltCredentialAliases ./modules/computer/infra/clients/process/` outside the sandbox: 223 tests PASS and one SKIP (`TestNativeDrainLeafHelper`). The 250-entry test inventory under all four existing native tags is identical before and after C6. Custom-tag suites remain separate for C8; the process package remains intact. The compiler input list and hashes were generated only after that successful run, with an unchanged-source check. Existing infrastructure-to-service and missing platform-test baseline findings were carried to the renamed paths rather than waived. This record establishes native source qualification, not packaging, installation, update or signed-in ChatGPT acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v26` requalifies `measure.go` for path-bound workspace approval (owner decision 2026-11-22): the workspace root and each approved scope root are captured live at launch, like subdirectories, instead of being compared with the saved device/inode pair, and every later check including the watchdog release compares against that capture. On 2026-11-22 on macOS build `26A434` arm64, Go 1.27.3 with `GOTOOLCHAIN=local` and approved Node 24.20.0, the Lead ran `go test -count=1 -v -tags farol_native_process -skip TestNativeSeatbeltCredentialAliases ./modules/computer/infra/clients/process/` outside the sandbox: 224 tests PASS (223 previous plus the new stale-saved-identity acceptance test) and one SKIP (`TestNativeDrainLeafHelper`). Only the `measure.go` hash changed; the qualified-process fixture (`process.go`) is unchanged. This record establishes native source qualification, not packaging, installation, update or signed-in ChatGPT acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v27` closes the remaining saved-pair uses on the Shell path. Connector Shell preparation measures the live root identity with no-follow `lstat` (`LiveRootIdentity`) and the command carries that witness instead of the saved pair; confinement joins the approval by workspace ID and path, and platform qualification measures each approved root live. Launch measurement, the watchdog release and result observation compare against that preparation witness, so a root replaced between preparation and launch still refuses. On 2026-11-22 on macOS build `26A434` arm64, Go 1.27.3 with `GOTOOLCHAIN=local` and approved Node 24.20.0, the Lead ran the same native command outside the sandbox: 224 tests PASS and one SKIP (`TestNativeDrainLeafHelper`). The `confinement.go`, `measure.go` and `platform.go` hashes changed; the qualified-process fixture (`process.go`) is unchanged. This record establishes native source qualification, not packaging, installation, update or signed-in ChatGPT acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v28` closes the selection-to-invocation gap left by path-bound approval: with no saved pair pinning secondary roots or `cwd`, the platform selection now keeps the directories it measured and `BindInvocation` refuses unless it measures exactly the same live directories, so a directory replaced on the same device between preparation and the original invocation is never adopted. Shell start and retained readback join the approval by workspace ID and path. On 2026-11-22 on macOS build `26A434` arm64, Go 1.27.3 with `GOTOOLCHAIN=local` and approved Node 24.20.0, the Lead ran the same native command outside the sandbox: 225 tests PASS and one SKIP (`TestNativeDrainLeafHelper`). Only the `platform.go` hash changed; the qualified-process fixture (`process.go`) is unchanged. The watchdog still receives `cwd` by pathname after the last Go recheck, so the running guarantee remains Seatbelt's. This record establishes native source qualification, not packaging, installation, update or signed-in ChatGPT acceptance.

Source registration is not release qualification. Disposable packaged MCP checks
cover bounded Bash, synthetic Git and observation of an original result after
MCP reconnect. Ordinary Git configuration/hooks, external Shell, cancellation and
subsequent retirement remain unqualified. A stop ACK can precede loss of the
supervisor's command-exit observation; the unknown original operation must remain
preserved without replay. A requested stop targets the original retained root,
then sends TERM once to the watchdog's own anchored group so ordinary descendants
close inherited pipes.
The observer survives that TERM to collect actual root exit and drain output.
An already observed root is not signalled again; its anchored group can still
receive the original stop while pipes remain open. The supervisor
finishes only after final observations and already queued control ACKs have been
written. Acknowledged control can settle with independently observed root/output
and supervisor completion; refused or lost control remains unknown. A refused
root or group stop retires only the observer with a failure status, without an
alternate signal. Detached or TERM-resistant descendants can still
retain pipes until the original deadline; neither accepted group TERM nor
observed pipe EOF establishes complete descendant cleanup. See [current approval boundaries](../../../../../docs/sandbox-approvals.md)
and [Computer parity](../../../../../docs/computer-parity.md) for the selected contract
and the separate native, source and installed evidence.

## Linux: the fence

On Linux the engine runs restricted connector commands behind `pkg/fence`. Linux is a development and server platform for now, not a released product: there is no Linux package, and no line of `tooling/shell-platform.json` speaks for it. That record pins the macOS route and the exact list of files in `infra/process`, so the Linux route lives beside it and no pinned file knows about it.

`infra/clients/confinement` takes the same command, approval snapshot and selection as the Seatbelt route and turns the approval into a `fence.Plan`. The plan names everything the command may reach. The pinned scope rules and the pinned child are not exported, so this package holds its own copy of both with the same refusals, states and answers; its tests hold them to that contract. There is no unfenced mode, no switch for one and no fallback.

### What holds the command

| Rule                                          | macOS (Seatbelt)                             | Linux                                                                                                                                                                    |
| --------------------------------------------- | -------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Approved roots                                | read, execute, write by approval             | the same, by Landlock on the measured directory object                                                                                                                   |
| Private directory                             | read and write, no execute                   | the same; removed when no process is left                                                                                                                                |
| System                                        | the pinned images and the discovered runtime | `/usr` and the loader's directories, read and execute; ten named public files and Debian's Python site file                                                              |
| Network                                       | denied, Unix sockets included                | denied: no socket of any family; only a connected stream pair. Landlock denies TCP as well                                                                               |
| File metadata                                 | denied outside the write roots               | mode, owner and times are changed by the supervisor on the object it proved to lie in a write root; extended attributes are read through an open file only and never set |
| Signals                                       | only to itself                               | only inside the command's own tree from Landlock version 6 (Linux 6.12); on an older kernel to nobody, itself included                                                   |
| Shared kernel objects, tracing, mounts, rings | denied                                       | denied by the filter                                                                                                                                                     |

Landlock adds rights below a directory and cannot take a part back. An exclusion inside a selected root is refused, as on macOS, whether or not the path exists yet. The same holds for the Computer state directory and, in a write root, for the engine's own file: macOS denies those two inside an approved root, Linux refuses the start. A mount below an approved root is refused too.

### What the filter answers

Landlock governs opening, executing, creating, removing, linking and truncating files, and TCP. The list below is one pass over both system call tables for what it does not govern: calls that signal or trace another process, name a file without a checked open, change metadata, or reach a kernel service. `ioctl` and `fcntl` carry many calls each, so for them the filter lists what is allowed and refuses the rest. It compares the 32 bits of a request that the kernel reads.

| Call                                                                                                                                                                                                                 | Answer                                                                                                                                                                                                                                            | Why                                                                                                                                                                                     |
| -------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- | --------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| another architecture, the x32 entry                                                                                                                                                                                  | the process is killed                                                                                                                                                                                                                             | other numbers would pass every rule below under another name                                                                                                                            |
| a number above 467                                                                                                                                                                                                   | `ENOSYS`                                                                                                                                                                                                                                          | the filter was written before the call; programs have to expect this                                                                                                                    |
| `socket`, `connect`, `accept`, `accept4`, `bind`, `listen`                                                                                                                                                           | `EPERM`                                                                                                                                                                                                                                           | no network, Unix sockets included                                                                                                                                                       |
| `socketpair`                                                                                                                                                                                                         | only a stream or a sequence of packets between the two ends                                                                                                                                                                                       | a datagram end can still name another socket                                                                                                                                            |
| `io_uring_*`                                                                                                                                                                                                         | `EPERM`                                                                                                                                                                                                                                           | a ring carries out calls that no filter sees                                                                                                                                            |
| `ptrace`, `process_vm_readv`, `process_vm_writev`, `pidfd_getfd`, `kcmp`, `process_madvise`, `process_mrelease`, `perf_event_open`, `bpf`, `userfaultfd`                                                             | `EPERM`                                                                                                                                                                                                                                           | another process, or the kernel's own machinery                                                                                                                                          |
| `kill`, `tkill`, `tgkill`, `rt_sigqueueinfo`, `rt_tgsigqueueinfo`, `pidfd_send_signal`                                                                                                                               | allowed where Landlock confines signals (version 6), otherwise `EPERM`                                                                                                                                                                            | any process of the user                                                                                                                                                                 |
| `fcntl`                                                                                                                                                                                                              | allowed: duplicate, flags, locks, pipe size, seals and the questions; otherwise `EINVAL`                                                                                                                                                          | an owner and a signal of a descriptor reach any process of the user; a lease or a notice watches a file                                                                                 |
| `ioctl`                                                                                                                                                                                                              | allowed: `FIOCLEX`, `FIONCLEX`, `FIONBIO`, `FIOASYNC`, `FIONREAD`, `TCGETS`, `TCGETS2`, `TIOCGWINSZ`, `TIOCGPGRP`, `TIOCGSID`, `TIOCOUTQ`, `FICLONE`, `FICLONERANGE`, `FS_IOC_GETFLAGS`, `FS_IOC_FSGETXATTR`, `FS_IOC_FIEMAP`; otherwise `ENOTTY` | `FIOSETOWN` and `SIOCSPGRP` signal any process of the user; verity, flags and btrfs snapshots change an owner's file through a descriptor open for reading; others type into a terminal |
| `prlimit64`, `sched_setaffinity`, `sched_setparam`, `sched_setscheduler`, `sched_setattr`, `setpriority`, `ioprio_set`, `migrate_pages`, `move_pages`, `get_robust_list`                                             | only on the caller, otherwise `EPERM`                                                                                                                                                                                                             | any process of the user                                                                                                                                                                 |
| `prctl`                                                                                                                                                                                                              | `EPERM` for `PR_SCHED_CORE`, otherwise allowed                                                                                                                                                                                                    | it puts another process into a core group; the other options are the caller's own                                                                                                       |
| `chmod`, `fchmod`, `fchmodat`, `fchmodat2`, `chown`, `lchown`, `fchown`, `fchownat`, `utime`, `utimes`, `futimesat`, `utimensat`                                                                                     | carried out by the supervisor, below a write root only                                                                                                                                                                                            | Landlock has no right for metadata                                                                                                                                                      |
| `getxattr`, `lgetxattr`, `listxattr`, `llistxattr`, `getxattrat`, `listxattrat`                                                                                                                                      | `EOPNOTSUPP`                                                                                                                                                                                                                                      | they read every file by name; `fgetxattr` and `flistxattr` stay, because the open was checked                                                                                           |
| `setxattr`, `lsetxattr`, `fsetxattr`, `setxattrat`, `removexattr`, `lremovexattr`, `fremovexattr`, `removexattrat`                                                                                                   | `EOPNOTSUPP`                                                                                                                                                                                                                                      | Landlock has no right for them                                                                                                                                                          |
| `name_to_handle_at`, `open_by_handle_at`, `inotify_add_watch`, `fanotify_init`, `fanotify_mark`                                                                                                                      | `EPERM`                                                                                                                                                                                                                                           | a file or a directory without a checked open                                                                                                                                            |
| `mount`, `umount2`, `pivot_root`, `chroot`, `move_mount`, `open_tree`, `open_tree_attr`, `fsopen`, `fsconfig`, `fsmount`, `fspick`, `mount_setattr`, `unshare`, `setns`, `clone` with a namespace flag               | `EPERM`                                                                                                                                                                                                                                           | another view of the files                                                                                                                                                               |
| `statmount`, `listmount`, `quotactl`, `quotactl_fd`, `syslog`                                                                                                                                                        | `EPERM`                                                                                                                                                                                                                                           | they tell about the whole machine                                                                                                                                                       |
| `clone3`                                                                                                                                                                                                             | `ENOSYS`                                                                                                                                                                                                                                          | its flags are behind a pointer; a C library falls back to `clone`                                                                                                                       |
| `add_key`, `request_key`, `keyctl`, `shmget`, `shmat`, `shmctl`, `semget`, `semop`, `semctl`, `semtimedop`, `msgget`, `msgsnd`, `msgrcv`, `msgctl`, `mq_open`, `mq_unlink`                                           | `EPERM`                                                                                                                                                                                                                                           | objects that all processes of the user share                                                                                                                                            |
| `seccomp`                                                                                                                                                                                                            | `EPERM` with the listener flag, otherwise allowed                                                                                                                                                                                                 | see the last section                                                                                                                                                                    |
| `reboot`, `swapon`, `swapoff`, `acct`, `settimeofday`, `clock_settime`, `sethostname`, `setdomainname`, `init_module`, `finit_module`, `delete_module`, `kexec_load`, `kexec_file_load`, `iopl`, `ioperm`, `vhangup` | left to the kernel                                                                                                                                                                                                                                | they need a capability, and the command has none and cannot get one                                                                                                                     |
| `stat`, `statx`, `access`, `readlink`, `statfs`, `chdir` and their other forms                                                                                                                                       | allowed                                                                                                                                                                                                                                           | they tell that a known name exists, and its metadata; every program needs them                                                                                                          |
| `getpgid`, `getsid`, `getpriority`, `ioprio_get`, `sched_get*`, `pidfd_open`                                                                                                                                         | allowed                                                                                                                                                                                                                                           | they tell that a process exists and how it is scheduled; the descriptor can be waited on, and nothing more                                                                              |

### Differences that stay

- Landlock has no right for `stat`, `readlink` or `chdir`. A command that already knows a path outside its roots can learn that it exists, its size and times. It can read neither its contents nor a directory's names.
- A mount that root adds below an approved root after the start is not seen.
- A name under `/proc` is not readable, `/proc/self` included.
- A hard link that already leads out of a root is followed, as on macOS. A command cannot make one.
- Watching a directory (`inotify`) is denied; tools fall back to polling.
- A background process ends with its command, even if it closed the output. On macOS only one that leaves the watchdog's group can stay.
- The engine refuses to run commands as root.
- Another program of the same user that kills the supervisor with KILL ends the command itself, but a deeper descendant can stay. The fence still holds it, and the outcome is unknown.

### Start and end

The engine starts its own binary as `farol process-fence supervise` with an empty environment and five pipes. The supervisor starts the same binary once more as the stage, in a new session. The stage opens and checks every directory by object, hashes the pinned executable, sets `no_new_privs`, the Landlock ruleset and the seccomp filter on its thread, and reports that it is armed. Only then does the engine ask for the current authority a last time and send the go. The stage executes the shell through the descriptor it hashed. Both hidden modes refuse a parent that is not the same binary.

A command may add seccomp filters and Landlock rules of its own, and a later one can only take rights away. The one filter that could give some back is one with its own listener: the kernel asks the newest listener first, and it could let a metadata change run without the supervisor. The filter therefore refuses the listener flag, whether or not the kernel would allow a second listener.

A failure of the stage is a refusal with one of the existing reasons, before anything ran; a kernel without a rule is `confinement_policy`. Such a start removes its private directory if that is still empty; an unknown one keeps it. The minimum is Landlock version 4 (Linux 6.7) on x86-64 or arm64. A stage that is lost without an answer is unknown. The end of its stream alone is no start: the supervisor also looks whether the process has become another program than the engine, or ended as one.

The command gets the soft limit of open files that the engine was started with. A Go program raises its own.

The supervisor is the reaper of the whole tree. A stop, the end of the engine, the end of the command and the time limit take the same path: TERM, half a second, then KILL to every direct child until none is left. No child left proves that no descendant is left, `setsid` and double forks included; the group cleanup is then `confirmed`. The public descendant fact stays `unverified`, because the process contract reports it so on every platform. While it kills it does not pause as long as it still finds a child that it has not signalled, so a tree that keeps forking does not outrun it.

A command that ends by itself and leaves processes running is told apart from one that was stopped: a read of it carries `endedLeftRunning`, and the tool answer says that Farol ended them. It is said of a clean tree only and is not stored with the result, so its absence proves nothing. macOS does not say it: its pinned watchdog reports no such fact, and a process that leaves the watchdog's group can stay there.

If a process will not go within five seconds, the supervisor says so once and the engine stops waiting: the supervisor fact and the operation are `unknown` and the group cleanup is `unverified`, although the command's own exit may be known. On macOS the operation is `exited` there. The supervisor stays and goes on until no child is left, also after the end of the engine.

The command's exit is recorded before its private directory is removed. A stop, a deadline or a lost authority after it changes nothing about the command, also while the processes it left are being ended.

### How Linux is qualified

The tests of `pkg/fence` and `infra/clients/confinement` run in `go test ./...` on hosted Ubuntu 24.04. They start real commands. Each rule also runs once with that rule taken out of the test's copy, and the forbidden effect then has to happen. The hosted kernel confines signals itself; one test also starts a command with the rules of the oldest accepted Landlock version, where the filter denies them. That is not a run on such a kernel. arm64 is covered by the filter's tables and tests of the program, not by a run. A developer's macOS run proves only the plan, the rights, the filter program and the state rules.

## Developer Shell direction and current evidence

Workspace only runs the owner's tools with the existing access snapshot,
execution lease, Seatbelt compiler and watchdog. The installed macOS policy
allows programs under approved roots, system and developer locations and
physical tool directories on the engine's inherited PATH. At login the engine
keeps non-system PATH entries first, then searches `~/.local/bin`, `~/go/bin`,
`~/.cargo/bin`, `/opt/homebrew/bin`, `/opt/homebrew/sbin`, `/usr/local/bin`,
the measured Git bin if available, `/usr/bin`, `/bin`, `/usr/sbin`, `/sbin`,
`/usr/local/go/bin`, `~/.volta/bin`, `~/.bun/bin`, the newest stable nvm Node
version's bin under `~/.nvm/versions/node` and `~/.asdf/shims`. Missing or
duplicate directories are omitted. Discovery skips nvm listings over 1024
entries. No startup files or version managers run. Each Git resolves its own
helpers and templates, including inside hooks. Without a measured installation
ordinary PATH lookup still applies. Linux keeps its separate surveyed search
path of `/usr/local/bin`, `/usr/bin` and `/bin`.

A tool directory supplies no write access. Go can read an approved module cache
even with `write=false`. The build and npm caches require write access. Each
unavailable cache falls back to private scratch. Go can execute tests there.
Only assigned scratch caches are reclaimed after a known start and supervisor
exit, drained output, settled control and confirmed group disappearance.
Unknown outcomes and unverified groups retain their caches. Cleanup failures
do not change the result. The 64 KiB command limit counts the script alone.
The environment has its own 64 KiB limit. The wrapper and watchdog keep their
existing limits.

The general toolchain can change without
changing the release pins. The separate finite Git and Python resource
selections below retain their own scopes.

| Concern                            | Current implementation                                                                                                                                                   | Required before general Shell selection                                                                                                                                                                            |
| ---------------------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| Filesystem scope                   | `scope.go` intersects the same owner and task snapshots. Read-only invocation narrows every selected root; overlapping exclusions or conflicting access refuse.          | Preserve physical root identity, revocation, read/write modes and explicit additional-root approval. A working directory, Git pointer or environment variable grants no access.                                    |
| Execution and runtime dependencies | Installed tools can read and execute in developer trees and PATH directories. The System rule excludes the volume namespace.                                             | Check tool discovery from the packaged host and preserve pinned image and bundle protection, mount rules and private scratch boundaries.                                                                           |
| Git                                | Root-scoped Git uses ordinary configuration, includes, hooks and explicitly approved metadata roots. The selected CLT closure supports its documented fixtures.          | Run standard Git and real hooks with their dependencies. Resolve linked `git-dir`/`common-dir` through scoped metadata access. Preserve unrelated staging and genuine hook failures.                               |
| Network                            | `NoNetwork` is separate from `ApprovedNetwork`; the latter requires both snapshots and the network capability. Its current semantics are broad.                          | Keep no network by default, including in hooks. Qualify separately granted network/loopback access and describe its actual breadth; a local commit does not authorize a push or download.                          |
| Privacy and runtime integrity      | Protected images, bundle, exclusions and mount checks constrain the selected policy. Path-based rules have the documented alias/hardlink limits.                         | Exercise credential, foreign-root, alias and mounted-volume controls with synthetic canaries. Define system and user-writable runtime-root risks without assuming object-level secrecy from a path grant.          |
| Process lifetime                   | Existing owners bind one attempt, original bounds, retained output and exact child observations. Root exit, pipe drain, group and descendant cleanup are separate facts. | Qualify long commands, hooks with background children, cancellation and reconnect. Retain unresolved effects and cleanup facts; an unknown result supplies no replay authority.                                    |
| Refusal reporting                  | Access decisions, policy construction and native execution are distinct boundaries.                                                                                      | Establish the actual refusal layer: admission, sandbox startup/enforcement, filesystem permission, command/hook failure or unknown transport outcome. Preserve closed diagnostics and original operation identity. |

Use standard shell and Git interfaces with the existing approval and operation
owners. Keep hook execution unchanged, and fail closed if sandbox startup or
admission fails. A new Git command API, separate hook permission store or
unconfined fallback would change this contract.

Native qualification must cover a disposable developer workspace with:

- Bash composition, a project-local script, actual Go and Node tools,
  Python 3.12 standard-library imports and `gitleaks`, using the qualifying
  host's discovered dependency paths;
- standard stage/unstage/commit with enabled Python/tool-dependent `pre-commit`
  and `commit-msg` hooks, real hook rejection, linked metadata, two roots with
  different modes, and preserved foreign staging;
- explicit refusal controls for ungranted files, credentials, metadata,
  network/loopback, aliases, mount changes and revoked authority, with baseline
  canary access and actual effects recorded separately;
- a retained long-running command and owned-child observations, separating
  root wait, output EOF, group/descendant facts and any partial effects after
  cancellation or deadline.

The disposable root scoped tests in `prepare_test.go` exercise tools,
Git hooks, refused access and deadline cleanup. The original process group
and any escaped descendants require separate evidence. These tests do not
qualify a package, installed app or live connector.

## Selected Command Line Tools Git data

The trusted `GitRuntimeResources` declaration adds only the selected CLT Git's
finite system configuration and template files. The checked-in closure contains
17 files and three directory listings. The authenticated build checks their
hashes and protected root-owned parents; native selection additionally checks
APFS mount boundaries, identities, permissions, directory listings and continuity.
Preparation retains the original data descriptors and rechecks them before launch.

The Seatbelt profile grants literal reads, denies data execution and writes,
and preserves protected resource ancestors. Kernel mount checks apply on every
resource access. This is neither a general Command Line Tools directory grant nor
an extra workspace. It adds no network, Keychain or executable authority. Normal
Git configuration, templates and project hooks are used without system-config,
template-directory, signing or hook overrides.

`TestNativeCLTGitRuntimeResources` uses the actual declared CLT data with a
disposable HOME/project and exercises init, add, commit, log, a project hook and
linked worktree commits under Seatbelt. It also verifies retained descriptors.
That native fixture does not prove the packaged support binding, an external MCP
journey, arbitrary descendant cleanup or networked Git. Those acceptance layers
remain separate.

## Bounded GS1 Git read selection — source only

`SeatbeltSelection.Git = QualifiedGitRead` with its non-nil `GitReadSelection`
adds an explicit strict read selection to the existing producer. It requires
the SAME captured `LegacyProtectedFiles` owner/task policy; it cannot silently
switch a saved policy or reinterpret `approved-roots-v1`. Existing `DenyGit`,
`WorkspaceGit` and `RootScopedGit` behavior remains unchanged. The name describes
the required native gate, not an already acquired qualification certificate.

The trusted binding contains the pinned Git executable path, exact worktree,
Git directory and common directory, and each directory's device/inode identity.
`Command.Root`/`RootIdentity` retain the original approved root; `Command.Cwd`
must equal the worktree and the selected task subtree. The selected approved
workspace must have `GitHistoryApproved` and matching `GitMetadata` paths.
External linked-worktree metadata and tool/config roots must independently
exist in both the captured approval and task grant, with physical identity,
subtree scope and Shell verification. Discovery, HOME, PATH and a `.git` pointer
grant nothing. Missing or conflicting authority refuses before reservation.
Explicit exclusions currently refuse this multi-root selection rather than
being dropped. Broad HOME/protected-store scopes remain refused.

`GitReadArguments(binding, view)` constructs exactly `GitReadStatus`,
`GitReadDiff` or `GitReadStagedDiff`. The existing Prepare invocation carries
that exact argv and empty stdin. Other options, an alternate executable/cwd,
environment injection or `Write=true` refuse. Every selected root is narrowed
to read access; only private scratch and normal output devices remain writable.
The existing profile digest seals the Git binding and approved ancestors.
Preflight opens all three directories relative to retained approved ancestor
descriptors, checks the supplied identities and rechecks all named paths before
the single existing dispatch. Partial measurement failures close every acquired
handle. These are preflight observations, not continuous exec/object guarantees.

Explicit `--git-dir`/`--work-tree` and `GIT_COMMON_DIR` prevent pointer/config
discovery from choosing another metadata path. Optional index locks are disabled
and the pager is suppressed for bounded output. Normal Git config/includes,
hooks, fsmonitor, diff drivers and interpreter/toolchain execution are not
secretly disabled or redirected to an alternate HOME. Their actual files and
executables still need approved scopes; granting HOME's value supplies none.
Read-only scope may refuse a tool requiring writes. Arbitrary process trees
remain unqualified. There is no new executor, shell parser, result owner,
admission store, journal or fallback.

### Exact Lead glue and remaining gate

At the historical GS1 base, `boot/nativeruntime.go` left `connector.processes`
unset. The current normal producer above fills that seam for `RootScopedGit`,
but does not select the closed GS1 views. `app/capabilities/write` still
composes Shell only with both a process producer and a mutation owner;
`apps/engine/modules/computer/app/services/process` owns retained StartProcess/ReadProcess/CancelProcess over the attempts of
`app/capabilities/command`. Catalogue refresh
cannot select the separate GS1 producer.

Lead can map only the three closed input views to `GitReadArguments`, build the
trusted `GitReadSelection` and `Command` from the SAME immutable lease snapshot,
then compose `NewSeatbelt` with the actual independent `Qualification`. Use its
`Environment(false)` on the empty-args/empty-stdin/unbound trusted template and
the existing `NewSupervisedPreparer`.
Prepare on the SAME selected instance with the existing runtime/session/model/
admission binding, and return that exact `client.Prepared` plus
`NewObservationWorkspace` for the original root to the
`capability.ShellSelector` that boot wires as `Deps.Shell`.
Keep the existing reservation/result/reconnect owner and original deadline.
No app/contract/schema DTO extension is needed for this source selection.
The only additive trusted composition input is `SeatbeltSelection.GitRead`.
The string request must never be passed to a shell or arbitrary argv parser.

This patch does not supply the missing production `Qualification`. Its current
one-shot fixture implementation is restricted to disposable `/private/tmp`
roots and cannot certify an actual writer. The historical readable protected
hardlink remains a failing gate. Before activation Lead must provide effective
object/alias confinement evidence for the exact roots and launch, with normal
config/toolchain behavior, and qualify the retained process lifecycle in the
serialized native lane. Path-only Seatbelt or a nil-returning callback is not a
substitute. A changed policy or additional root requires normal owner authority;
it cannot be invented to make this constructor pass.

CPU regressions cover closed views, all-root read narrowing, scope/metadata/
identity drift, descriptor retention and partial closure, existing Prepare and
pre-reservation refusal, and retained binary reads without a second dispatch.
The watchdog double retains a clean root exit and output as `Unknown` with
group/descendant cleanup unverified. That is not real Git status/diff, native
hooks/toolchain or external reconnect evidence. Host qualification, root wiring,
aggregate/risk review and real GS1 acceptance remain Lead-owned. Historical
refused/unknown operations are neither replayed nor replaced.

The opt-in `approved-roots-v1` compiler is documented in [Root-scoped access and approvals](../../../../../docs/sandbox-approvals.md). It preserves the existing process/lease/journal owners; the compiler alone grants no execution authority. Current conditional product wiring is described above. The strict credential-alias gate below remains historical evidence for the legacy policy, not a qualification of the new root-scoped contract.

This source slice owns one process operation in Go. Its controlled tests do not
qualify native execution. The root-scoped product producer uses the same
watchdog.

The opt-in Darwin test `TestNativeSeatbeltCredentialAliases` is an explicit
native policy gate (`go test -tags farol_native_process
./apps/engine/modules/computer/infra/clients/process -run '^TestNativeSeatbeltCredentialAliases$'
-count=1`). It runs one bounded `/bin/cat` child under the actual generated
Seatbelt profile, using only disposable synthetic files. On October 6, 2026,
the allowed baseline succeeded and direct credential, symlink and outside-root
reads were denied, but a hardlink revealed the protected synthetic content.
The exact child exited and the gate **failed**. This demonstrates a confinement
gap, not process/product qualification. Do not activate that legacy-policy
selection or substitute a permissive qualification callback while its gate is unresolved.
The build tag keeps this real native operation out of ordinary pure tests.

## Trusted composition

For each command `app/services/process` supplies the selected participant's
execution lease and a prepared native launch, and the attempt of
`app/capabilities/command` supplies a durable reservation owner, to
`Open` of the `ProcessEngine` port. `app/capabilities/process` implements it with
a dedicated no-IO gate per command and the clock boot gives it.
`inbound/rpc/process` maps the service's results and failures to the wire.

Start/Read/Cancel requests contain only operation/handle correlation and bounded
output offsets. The captured physical-root seal must still match current Computer
permission. The selected workspace must have current shell verification. A
reconnect cannot replace the captured execution lease or widen the prepared
command.

`infra/process.New` captures and copies a trusted `Command`. Native Start requires
its sealed `Seatbelt` producer; a bare nil-returning `Qualification` callback
cannot reach the old direct executable path. The compiler and its binding execute
nothing. It requires an independently implemented native `Qualification` for the
exact wrapped launch. That port is read-only current evidence inspection, never a
probe, provider call, command dispatch or operation reissue. This package has no
positive native qualification producer: the held-role synthetic conformance
attempt was removed with that role (see
[Held-role native primitives](#held-role-native-primitives-removed)).

Native preflight measures the approved root, canonical cwd, an operation-private
0700 scratch directory with exact owner/device/inode, and every selected
executable plus `/usr/bin/sandbox-exec`. Measured executable descriptors stay open
through the single start attempt. These measurements do not prove continuous
kernel/pathname identity or effective policy enforcement. The qualified mechanism
and native witnesses remain activation prerequisites owned by normal composition.

Direct and supervised producers share the same measurement implementation. It
retains the executable descriptors through the single start attempt; measurement
failure cannot reach the start. Separate disposable Darwin tests cover changed
roots, scratch modes/identity, symlink/hardlink and executable-pin refusals, plus
actual descriptor retention and closure after partial measurement. Those tests
execute no command.

Environment is explicit, including the empty-environment case. Parent environment
is never copied. Command input and environment remain transient private process
inputs; the reservation contains correlation, digest and deadline, not command
text, input, output or credentials.

## One attempt and current authority

The existing journal owner implements `Reservation.Reserve`. Its known durable
receipt must exactly match the immutable intent before the native attempt.
Existing, missing, crossed or uncertain receipts never authorize another spawn,
including after restart. The service records an irreversible refused/unknown
start; repeating Start observes the same selected outcome or handle.

Permission is checked before reservation, after reservation, after native
preparation immediately before Start, and for final output disclosure. IO never
runs inside Computer or peer inspect callbacks. The root injects the selected
published current Chat peer through the existing execution lease; there is
no process-specific authority system or latest-task lookup.

The fixed deadline remains the original lease deadline. Root-scoped Shell has
up to ten minutes for preparation and execution, capped by current owner expiry.
Legacy Shell and ordinary read/mutation leases retain their 15-second budget.
Progress reads use a separate short READ lease and never renew the process.
A current-owner watch stops after its first denied/unknown observation and requests
cleanup on the already owned child. Cancellation, timeout, authority loss and
output overflow share one irreversible signal attempt. A refused/unknown signal
is not followed by escalation, a new signal, another executor or a numeric PID
probe.

## Native evidence and output

The production boundary uses `os/exec` and retains the exact `os.Process` object.
It calls Wait once on that child and signals only through that owning object.
There is no lookup or kill by numeric PID/PGID. The Darwin producer creates a
dedicated group but does not infer the group's identity or absence after reaping
its leader. Linux has [its own route](#linux-the-fence). Other platforms refuse native start.

Root Wait, pipe drain, group cleanup and descendant cleanup are separate facts.
The direct producer always reports group and descendant cleanup as unverified
when root Wait settles. A clean root exit, an accepted cancellation request or a
lost Wait observation cannot produce terminal-complete or a qualified Claude
result. Unknown remains sticky. No fake supervisor supplies positive proof.

Retained stdout/stderr share a 4 MiB ceiling. Each read returns at most 64 KiB from
each stream, with byte offsets and independent byte copies. The public DTO carries
base64 rather than assuming UTF-8. Root exit uses bounded pipe drain; incomplete
drain also prevents terminal-complete. Output is disclosed only under the current
selected authority. Cleanup control may still target the retained exact child
after output permission expires; it does not renew that permission.

## Required integration and qualification

Lead owns root boot/cmd/transport and journals. Product activation still needs:

- exact durable reservation/result receipts and authoritative reconnect routing;
- a qualified native confinement producer for the selected immutable command;
- an anchored supervisor with qualified group/cohort and parent-death cleanup,
  composed through the existing Go executable's root entry;
- native disposable qualification of root exit, descendants, signal refusal,
  deadline, output/backpressure and crash windows;
- normal product shell/Git and Claude journeys, then duplicate-executor retirement.

This slice does not create a second Go helper/watchdog or private wire protocol.
It does not restore a process from a PID or infer live admission from journal or
startup bytes. Root-owned integration must preserve existing unknown/refused
operations without retry or probing their children.

## Verification scope

The application tests use clock-controlled authority, reservation and native
boundary doubles. They cover fixed expiry, revoke/generation/root changes,
reservation-before-effect, restart/unknown/conflict, immutable handle selection,
current output disclosure and cancel ACK versus terminal facts.

The infrastructure tests inject the private OS boundary and manual timer. They
exercise one owning handle, Wait uncertainty, output paging/limits, deadline,
owner loss and a refused signal without invoking native spawn, shell, signal,
daemon or provider. A positive cohort observation is supplied only by a labelled
application parser double; the real direct producer never emits that proof.

Race/full CI, native tests, independent risk review, package, installed route and
live provider qualification are outside this bounded source result. Completed
source checks cannot be promoted to those evidence levels.

## Selected invocation construction

`infra/process.NewPreparer(runtimeID, template, qualification, clock)` builds
one command from a trusted template and one exact invocation. Template owns
executable/hash, workspace/root/cwd/physical identity, write mode and explicit
environment. Template args/stdin/binding must be empty so it cannot silently
prepend/replace the selected input. The required Qualification has no permissive
default; NewPreparer itself executes nothing and never calls Qualify.

The invocation is one exact runtime/session/model/admission plus bounded
arguments (at most 256 / 64 KiB) and stdin (at most 1 MiB). The profile and its path
parameters, which `sandbox-exec` takes as arguments too, grow with the approved
folders and have limits of their own (4,096 / 512 KiB with the command). The configured runtime
ID must match. Preparation retains independent copies and permanently rejects
payload rebind. These values are correlation only; none is a token that grants
permission.

The actual native mapping puts arguments/stdin into the existing Command and
runtime/session/model/admission into its optional Binding. Its digest covers all
these values plus trusted executable, environment and physical scope. Absent
Binding is omitted from JSON so legacy command fingerprints stay unchanged.
Command/input stays transient; root reservation stores only existing intent,
correlation, digest and original deadline. No journal/result/ACK owner is added.

Prepare validates current authority before and after the producer construction,
then discloses the bounded metadata under the same owners. No preparation IO runs
inside either owner or application gate. Start refuses unprepared/pending state,
checks immutable seal/invocation drift and uses the existing durable Reserve ->
current guard -> one Spawn path. Refused/unknown preparation/start cannot be
reconstructed, moved to another executor or reset by a new turn/reconnect.
Known preparation survives denied disclosure and can be observed without building
again. The original deadline is never reset. The invocation constructor accepts
up to the ten-minute process ceiling; trusted admission selects the actual
budget, and legacy native strategies retain their existing shorter limits.

### Concrete remaining dependency before real Claude

The selected constructor is usable source; it does not qualify O4. Root must bind
one published contract per admitted invocation, inject actual durable reservation
and retained result/reconnect ownership, an explicit approved CLI/hash/environment
and an effective Qualification for that exact command. Qualification must enforce
filesystem/credential/network/Git restrictions and reject permission bypass,
`--bare`, alternate authentication HOME and model/session mismatches as applicable
to the selected provider policy. Tasks must map its exact session/model/admission
and supported flags/input format through this contract and interpret correlated
structured provider observations. No Task source is changed in this increment. Stdin is one initial immutable byte
payload, not a persistent input/steer channel. Exact-session continuation needs a
new legitimately admitted invocation after the prior invocation's qualified
settlement, keeping the SAME provider session and supported resume flags. An
unknown prior invocation cannot be replaced to obtain continuation.

The direct Darwin producer still measures paths/executable before spawn rather
than proving descriptor continuity through exec, and still retains only the root
os.Process. Root must compose an anchored supervisor/cohort producer through the
existing Go executable, with exact incarnation/operation ownership, qualified
parent-death cleanup and group/descendant settlement. It must retain authoritative
receipt/evidence across root exit, cancellation, timeout, observer loss and crash.
No numeric PID/PGID lookup or new helper/watchdog/authority/journal is supplied.

A real Claude terminal claim requires SAME admitted invocation, actual provider
result/session evidence, exact root Wait, bounded pipe drain AND qualified group
and descendant cleanup. Root Wait (even exit 0), Setpgid, Kill acknowledgement,
path/hash preflight and fake-port PASS are insufficient. Current direct producer
always reports cohort cleanup unverified; Computer therefore keeps Unknown rather
than promoting it to Terminal. Native qualification/disposable tests and a bounded
cheap selected CLI journey are Lead's lane. No provider or OS process was started
for this constructor's tests, and all prior refused/unknown operations remain
frozen. Full CI/race/native/review/commit/integration are still canonical-lane work.

## Restrictive Seatbelt construction checkpoint

Root composes `NewSeatbelt(selection, nativeQualification)` from the SAME selected
lease's coherent `port.AccessSnapshot`, exact runtime ID, selected executable/hash
pins, owner home, and one operation-private scratch path/identity. This bounded
implementation accepts scratch only directly below `/private/tmp` with a `farol-`
basename. Root owns creation, lifecycle and cleanup; this module creates no scratch
factory, journal, helper executable, scheduler or authority record. Snapshot copying
runs without IO. Approval/Grant remain the existing authority owners; the compiler
neither issues permission nor changes their lifetime. Current guards and the original
15-second execution lease remain unchanged.

Use `Seatbelt.Environment(write)` for the trusted template, then pass Seatbelt as
the existing Qualification to `NewPreparer`. Selected arguments/stdin/model/session/
admission continue through the published Prepare DTO unchanged. The optional
`Command.Confinement` binds profile/parameter/pin/scratch-identity content and exact
mechanism hash into the original reservation digest. Replacing policy after that
seal refuses. Legacy absent bindings retain their encoding, but native start
requires a runtime-bound selected invocation and the new confined launch.

The producer constructs `(deny default)`, exact selected subtree reads, workspace
writes only for the captured write mode with existing ownership, operation-private
scratch, literal pinned executable rules and read-only OS loader paths. Ancestors
receive literal metadata access only. Owner and Grant exclusions deny both read and
write; mandatory credential stores are denied under selected root and owner home,
with a nested ASCII-name pattern. Paths are passed as `-D` parameters, never
interpolated into SBPL. Newline/control/invalid paths, unknown modes, exact-only
shell scopes, changed generation/root/runtime/hash, denied cwd and injected env
refuse before native evidence or spawn. The native boundary constructs only the
`/usr/bin/sandbox-exec -D ... -p <profile> -- <selected executable> <args>` route.
Kernel application/start failure is never followed by an unsandboxed fallback.

Network defaults to unconditional deny, including undeclared loopback/IPv6 and
child networking. Network-allow selection is currently refused before effects;
no approved endpoint/IPC mechanism is invented. This does not yet qualify a real
networked provider CLI. External Git global/system config and prompts are disabled
through the exact environment; owner HOME and injected tokens/loader/config vars
are not inherited. Workspace Git is supported by the policy compiler only for
explicitly history-approved metadata/common-directory equal to the selected
subtree's `.git`. Linked worktrees/external metadata are refused. Repository-local
config/hooks remain subject to the same filesystem, literal executable and network
policy; arbitrary hooks/external owner config are not claimed as qualified parity.

Required native evidence still includes actual SBPL parsing and enforcement,
process-tree inheritance, undeclared local/external egress denial, symlink/hardlink
and case/Unicode/diacritic aliases, runtime/pin/descriptor continuity and hostile
repository config/hooks. Source regex/parameter tests cannot establish those OS
properties. Where this mechanism cannot enforce the existing authority semantics,
its native Qualification must refuse; passing a few happy-path probes cannot fill
that gap. This compiler checkpoint supplies no positive native qualification.

The anchored supervisor, parent-death control and complete cohort settlement remain
separate root-entry prerequisites. Direct root Wait/pipe drain still leaves group
and descendant cleanup unverified. No native process, runtime probe, real endpoint
or provider was executed for the compiler/launch tests. A labelled qualification
double tests only exact command mapping and refusal propagation. Independent review,
native/race/full CI, package, normal route activation and installed/live acceptance
remain Lead's serialized work.

`MatchesPolicy` is a pure check on the prepared launch. Current guards
recompile profile values from the SAME coherent current snapshot. The digest
must still match before reservation, native check and disclosure.
This prevents a broader parent/other participant profile, or a new exclusion below
cwd, from passing a cwd-only check. Comparison performs no IO or native evidence
lookup under owner/app gates. Permission and expiry stay with the existing domain
and execution lease. Whole-launch argv limits are checked before sealing/reservation.

## Held-role native primitives (removed)

The held-role primitives were removed on 2026-11-13. Nothing in production ever
constructed them: the anchor role (`NewAnchor`, `Anchor.Run`, its kqueue guest
observer and self-group stop), the anchored parent adapter (`NewAnchoredPreparer`
with its `AnchorBootstrap`/`AnchorLink` ports and `Preparer.RetainedHandle`), the
held guest (`RunHeldGuest`, the `HeldBootstrap.StartHeld` and `HeldGate` ports),
and the one-shot synthetic conformance attempt that only the held guest consumed
(`NewQualificationAttempt`, `NativeQualification`, `NativeFixture` and its Darwin
probes). The process exit no longer carries a cohort flag, because that parent
adapter was its only producer; the direct and supervised producers still report
descendant cleanup as unverified.

The root adapter that implemented `HeldGate` over the framed desktop wire, its
`computer.process.held.ready`/`computer.process.held.release` operations and the
`ComputerHeldIdentity`/`ComputerHeldBarrier` schema types were removed first, and
with them the transport's held-only request-ID helpers and terminal-rejection
mode. Reintroducing the role needs a new wire and native design, not a revert.

### Independent output EOF checkpoint

The focused CPU regression first reproduced the direct producer's incorrect
`ExitError => drained` classification. Memory-stream tests now cover both EOFs,
last bytes accompanying EOF, binary retention, missing/reused/shared witnesses,
forced-close/read/collector errors and short writes. Direct leaf wait/drain still
leaves group and descendant cleanup unverified. These are CPU evidence, not
native process, kqueue, confinement or production qualification.

Go 1.26.2's Darwin `os/exec` copier uses `io.Copy` from an `os.File` pipe; that
file's `WriteTo` delegates to the witness's `ReadFrom`. The witness strips further
copy optimizations to observe actual EOF and successful retention. If a different
copier bypasses the witness, classification fails closed. Collectors keep the
existing bounded nonblocking requirement. Input acceptance is a separate fact:
a quick-exit stdin EPIPE is not output EOF or command-input acceptance.

`TestNativeOwnedLeafDrain` is prepared behind `farol_native_process`. It uses the
exact built Go test image as a disposable synthetic leaf, large unread stdin,
binary stdout/stderr, nonzero exit and one original-handle signal exit. It retains
one original `Cmd`/`os.Process`, waits once, bounds drain and self-expiry, and keeps
unknown evidence rather than retrying or selecting another launcher. This is a
lower-boundary lifecycle fixture without a Qualification callback, shell, legacy
watchdog, connector, held role or kqueue/no-fork certificate. It cannot qualify an
arbitrary process tree or the production route. On failure its remaining cases
stop; an unknown wait/drain/stop retains the exact disposable directory.

CPU and compile-only checks:

```sh
GOCACHE=/private/tmp/farol-shell-lifecycle-go-cache go test ./apps/engine/modules/computer/infra/clients/process -count=1
GOCACHE=/private/tmp/farol-shell-lifecycle-go-cache go test -race ./apps/engine/modules/computer/infra/clients/process -count=1
GOCACHE=/private/tmp/farol-shell-lifecycle-go-cache go vet ./apps/engine/modules/computer/infra/clients/process
GOCACHE=/private/tmp/farol-shell-lifecycle-go-cache go test -tags farol_native_process ./apps/engine/modules/computer/infra/clients/process -run '^$' -count=1
```

After Lead confirms exclusive serialized native-lane access, run the following
exact selector once with normal local tooling permissions. A denied/unknown
operation stops this route; do not retry or reroute it:

```sh
GOCACHE=/private/tmp/farol-shell-lifecycle-go-cache go test -tags farol_native_process ./apps/engine/modules/computer/infra/clients/process -run '^TestNativeOwnedLeafDrain$' -count=1 -v
```

On 11 October 2026, the exact selector above passed once on source
`52085c1d88039a618c7450c1acb2a177aea5fa9a`, Darwin ARM64 with Go 1.26.2,
after the serialized OTA lane completed. Both synthetic leaf cases retained
one original Wait and both output EOF/copy witnesses; quick nonzero exit used
no stop, and the signal case used one original-handle stop. The test image
SHA-256 was `bbc84089c7846d406b947fc7bc5e301f4bd9be2bef235377fbf99094a8701dd5`.
Group/descendant cleanup and stdin acceptance remain unverified by this test.

Root-owned activation, effective confinement, a qualified descendant settlement
mechanism, descendant/unknown cases, independent review, aggregate
checks, package/installed/live and release gates remain open. `connector.processes`
remains unset; no shared contract, authority, boot/schema or desktop change is
included here.

### Watchdog owned-group cleanup

The production watchdog keeps its own PGID anchored while it sends TERM and,
after at most 500 ms within the original deadline, KILL. An ordinary root exit
with inherited pipes still open selects that same stop after the exit report;
no command is restarted. A refused signal remains fenced. After the exact
helper Wait and complete, unfenced root/output report, the native owner makes
read-only `kill(-pgid, 0)` observations for at most 250 ms within the original
deadline. Only ESRCH sets `GroupCleanup=confirmed`. A live/reused group, permission
error, failed Wait or lost output stays unverified. No post-reap effect signal is
sent to the numeric PGID. `DescendantCleanup` remains unverified for processes
escaping with `setsid`; group confirmation does not manufacture a cohort witness.

The current collector may settle a durably published exit with this group
witness, and ordinary fresh admission accepts that unchanged canonical terminal.
The earlier preserved recovery/inspection predicates retain their original
requirements. Disposable native watchdog tests cover exit 0, inherited background
pipes, ordinary same-group child/grandchild cleanup and one Cancel; they are
separate from package, installed and provider acceptance.

Platform record `macos-26A434-arm64-installed-runtime-v29` pins the same sources under `apps/engine`: only their import paths, and the order of those imports, differ from `macos-26A434-arm64-installed-runtime-v28`. Its native qualification on macOS was never run.

### The watchdog as a mode of the engine's executable

The restricted macOS producer starts its watchdog from the engine image.
`spawn.go` runs the
measured `Backend` pin as `farol shell-watchdog` (`anchor.go`, its messages in
`message.go`), with an empty environment, the measured `cwd`, a group of its own
and one end of a socket pair as descriptor 3. The pair is made under
`syscall.ForkLock`, so no other process that the engine starts can inherit the
engine's end and keep the watchdog from seeing the engine's death.

The watchdog is an ordinary POSIX program: one goroutine that leads the group,
takes one `prepare` or `prepare-full` and one `start`, and writes the messages that `ipc.go` reads.
It refuses to run outside a group of its own or without that socket, opens no file
of Farol and reads no environment. The launch metadata carries no program text and
no separate helper image any more (`farol-shell-launch/2`,
`farol-shell-support/2`).

The deadline ends a command as soon as either clock has passed it: a timer, and
the time of day, asked once a second, because timers stand still while a Mac
sleeps. A clock that is set back neither ends nor prolongs a command. The deadline
and the 500 ms between TERM and KILL also bound a message that the engine does not
take. A watchdog that a signal was refused to ends with status 84 and leaves its
group. The engine takes that status as unknown even when the message about it was
lost: the command's told exit and output stay, no cleanup is claimed, and the
state reads `unknown`.

The group gets one TERM. A member that is started after it, or loses it while it
is being started, lives until the KILL. If it holds an output pipe, the watchdog
never sees the end of that pipe and tells no `close`: the exit and the output stay,
the drain and the cleanup are not claimed, and the state reads `unknown`. The
watchdog on Node had the same limit. A failed transport test prints when each
message came and who was in the group during the grace.

The last KILL goes to the whole group, the watchdog with it. macOS lists the
members of a group first and signals them after that, so a member that is being
forked at that moment is missed, and nobody in the group can repeat the signal. The
engine does it: it sees the watchdog's end without reaping it (`waitid` with
`WNOWAIT`), so the group's number cannot be given to anybody else, repeats the KILL
until no living member is left, for one second at most, and only then reaps. It does
so only when a signal ended the watchdog, never after status 84, and stops
signalling when a KILL is refused to it. The members are looked at, because the
answer of `kill` does not tell: for a group of zombies macOS gives the same `EPERM`
as for a member that may not be signalled. Whoever outlives the second leaves the
cleanup `unverified`. **A gap remains on macOS when the engine itself is dead:** the
watchdog then ends the group alone, and a member that it misses lives on.

The transport tests in `spawn_test.go` run that whole path on Linux and on macOS. On
Linux they also run a confined command under it. There the Linux fence stands in for `/usr/bin/sandbox-exec`: the engine's half, the watchdog and the fence
are the real ones, and the Seatbelt profile is not judged. This is a test of the
macOS route on Linux, not the Linux product route, which keeps the fence's own
supervisor.

**Current record.** `tooling/shell-platform.json` names
`macos-26A434-arm64-engine-watchdog-v44`. Only the text of the pinned files changed:
imports are called by package and role, and every field has a line of its own. The
syntax trees are those of v43. The launch, the profile and the watchdog are those of v40.
On 2 January 2027, on the owner's Mac outside any sandbox, each of these passed on
its first run:

- the first three commands below: 73, 276 and 2 tests;
- `^TestNativeWorkspace` of `infra/clients/shell` with the tags of the third
  command: 2 tests;
- `^TestNative(Workspace.*|InstalledPythonGit.*)$` of the adapter with the same
  tags: 8 tests;
- `^TestNativeBrainLikeLauncher$` of the adapter with the same tags;
- `task dev:test:tools`, once.

The skipped tests are the helper entries that only another test starts, the
probe of an installed bundle, which runs only with `FAROL_PROBE=1`, and two tests
of the Linux fence.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v43`, where functions that only tests called left
the pinned files and names changed: a measured folder is `workspace.Root`, a prepared
launch is `client.Prepared`, and the errors are `domain.NativeFailure` and
`domain.ProcessFailure`. The same checks passed for it on 1 January 2027, each on its
first run.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v42`, where only names changed: the clock came
from the kernel and the view of the rights became `authority.Snapshot`. The same
checks passed for it on 31 December 2026, each on its first run.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v41`, where names changed too: imports,
variables, `Deps` and `NewPrepared`. The same checks passed for it on
31 December 2026, `task dev:test:tools` twice.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v40`. The adapter moved to
`infra/clients/process` and one import of a pinned file changed with it. The four
commands below and `^TestNativeWorkspace` of `infra/clients/shell` passed for it on
31 December 2026.

Two more checks failed once each and then passed on the same source, while the
load average of the Mac was between 13 and 71:

- `^TestNative(Workspace.*|InstalledPythonGit.*)$` of the adapter: two Git tests
  ended with `PROCESS_NATIVE_UNAVAILABLE`, then three runs passed.
- `task dev:test:tools`: the engine refused a Shell start with
  `PROCESS_NATIVE_REFUSED`, then two runs passed.

The cause of neither failure is known. The refusal records no reason.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v39`. The adapter took its port and domain
types from `app/ports/client` and `domain/process`. A search path entry that holds
a private store of HOME grants nothing, and every denial follows the metadata of
the tool folders' parents. The four commands below, `task dev:test:tools` and
`^TestNativeWorkspace` of `infra/clients/shell` passed for it on 30 December 2026.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v38`. It changed tool discovery, Git helper
selection, offline cache access, scratch cache cleanup and the command budget. The
four commands below, `task dev:test:tools`, the v36 check and `^TestNativeWorkspace`
of `infra/clients/shell` passed for it on 30 December 2026 on the owner's Mac outside any
sandbox.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v36`. Workspace only
now allows installed developer tools. The four commands below and
`task dev:test:tools` passed for it on 30 December 2026 on the owner's Mac
outside any sandbox, and so did
`GOFLAGS=-p=2 nice -n 10 go test -count=1 -v -tags farol_native_root_scoped,farol_native_process ./apps/engine/modules/computer/infra/clients/process -run '^TestNative(Workspace.*|InstalledPythonGit.*)$'`.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v35`. Pending watchdog
startup now follows cancellation until the ready handoff. The four commands
below and `task dev:test:tools` passed for it on 30 December 2026.

**Previous qualification.** The previous record was
`macos-26A434-arm64-engine-watchdog-v34`, which adds the open input and the
rolling output of Full commands. On 30 December 2026 the four commands below and `task dev:test:tools` passed for it on the
owner's Mac outside any sandbox.
Image parents must belong to root or the current user. None may be world-writable.
Only `/Applications` owned by root and group admin (UID 0, GID 80) may be
group-writable. An administrator can already replace the app there. All parents
inside the bundle keep the stricter rule. The image digest and bundle identity
still have to match.

**Previous qualification on macOS 27.0.1, build `26A434`, arm64.** The previous
record was `macos-26A434-arm64-engine-watchdog-v30`. On 25 December 2026
these commands passed on the owner's Mac outside any sandbox at `64f23fb22`, and so
did `task dev:test:tools`, which runs Shell and Git through the built engine:

```sh
go test -count=1 -v ./apps/engine/modules/computer/infra/clients/process -run 'Watchdog'
go test -count=1 -v -tags farol_native_process -skip 'TestNativeSeatbeltCredentialAliases' ./apps/engine/modules/computer/infra/clients/process
go test -count=1 -v -tags farol_native_root_scoped,farol_native_process ./apps/engine/modules/computer/infra/clients/process -run '^TestNativeRootScoped(SupervisorBash|PinnedSleepCancellation)$'
go test -count=1 -v -tags farol_native_process ./apps/engine/boot/container -run '^TestNativeFreshShellQuitAndWritableReopen$' -ingress-native
```

The first two judge the program and the Seatbelt rules, the third a confined Bash
under the watchdog with its output and its cancellation, the fourth two engines in
turn with a real Shell command each. The fourth was removed on 31 December 2026
with the tests of the container: a new qualification runs the first three,
`^TestNativeBrainLikeLauncher$` with the tags of the third and `task dev:test:tools`,
which starts Shell through the built engine. The launcher test holds the declared
digests of the system tools against those of the qualified Mac; the cancellation
test of the third command pins the sleep of whatever host it runs on. `TestNativeSeatbeltCredentialAliases` stays excluded and
unqualified. Not covered: a real sleep of the Mac, a package and an installed
application.

A later change of a pinned file needs a new run. Until then the record takes an id
that begins with `NOT-QUALIFIED`. The builder, the package gate, the desktop host and
the engine accept such an id, because the native run and `task package` on the
owner's Mac need them. A release does not: `tooling/release-candidate.mjs` reads the
record of the exact commit first, both when a tag is prepared and when a draft is
published, and refuses such an id (`RELEASE_CANDIDATE_SHELL_NOT_QUALIFIED`) and a
record it cannot read. A release published by hand on GitHub passes no such step.
