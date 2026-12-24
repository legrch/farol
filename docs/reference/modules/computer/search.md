# Go workspace search

The owning service and filesystem adapter are source foundation. External MCP,
ordinary Dev, native and packaged qualification remain separate exits. This slice
uses the existing execution lease and final authority check. It adds no approval
store and launches no interpreter.

The Settings `computer.search-workspace` command is `computer.folder.search` →
the [folder owner](folder.md) → the Computer Settings service → the existing Go
filesystem search. Its Go owner requires explicit Search capability from the
current owner publication, checks that publication before dispatch and
disclosure, and keeps the original fixed lease. It creates no Task, Chat
participant or alternate filesystem owner. TypeScript retains command/IPC mapping
only. A missing, refused or unknown Go response never dispatches the legacy
Python workspace helper. That helper remains in other
compatibility paths until their separate cutovers; its resource is not yet
retired. Source transport and portable fixtures do not prove clean-Mac,
packaged-process or installed acceptance.

Search accepts a conservative RE2 subset: Unicode literals, character classes,
groups, alternatives, anchors, flags and standalone quantifiers. Python-only
constructs and shorthand escapes with different Unicode meanings are refused,
including `\w`, `\d`, `\s` and `\b`. Full Python regex compatibility is not
claimed. Unsupported patterns produce `WORKSPACE_INVALID_REQUEST`; they do not
select the old helper. External tool documentation must expose this limitation
before activating this adapter.

A `.git` directory below the selected path is searched after everything else, so
that it cannot fill the result before the sources are read.

A folder search leaves out what the `.gitignore` files exclude. A folder that the
request names is searched although it, or a folder above it, is excluded, and so is
everything in it that no rule excludes by its own name or path; a named file is
searched whatever the rules say. A rule that excludes every name directly in the
named folder (`*`, `dist/*`, `build/**`) is passed over too when the folder or one
above it is excluded, when such a rule of a folder above names it, or when the
folder's own `.gitignore` has one and no exception, as a Python virtual
environment's does. In any other folder `*` with its `!` exceptions stays, as the
list of what to search.

Results use workspace-relative paths and one-based LF line numbers. Each excerpt
contains at most 500 code points. The adapter bounds results to 100 matches,
8 MiB per file, 64 MiB per scan, 100,000 entries, 10,000 directories and depth 64.
It checks the five-second deadline between native operations, and inside a line
longer than 64 KiB. This is not a guarantee that an individual blocked filesystem
syscall returns within five seconds. A search that reaches the deadline answers
the matches it has proven, with `ScanLimited`. A cancelled request, a lost right
or an ended lease still answer nothing.

The searches of one engine, the owner's Settings search included, share eight
places; one that finds none waits in order. The wait counts against the fifteen
seconds of an execution lease, and a search that cannot have at least one of them
left never starts and ends as `WORKSPACE_SEARCH_TIMEOUT`. See
[the connector](connector.md#members-are-connections).

`ResultLimited` and `ScanLimited` are independent. Neither a partial result nor
an empty partial result proves absence. A file or directory below the selected
path that changes while it is searched, or that the account cannot open, or a
directory it can list but not enter, sets `ScanLimited` and nothing read from it
is returned. The same change of the selected path itself, or a replaced root,
refuses the search, so no text is returned that was not proven current when it
was read. A file with more than one name (a hard link) is left out and sets
`ScanLimited`.

The answer counts what the walk passed over in `unshown`: links, hard-linked
and special files, names Farol does not take, files over the per-file bound and
files that are not text, and `stoppedEarly` where the time or byte bound ended
the walk before every file. It never counts what the exclusions or the file
policy deny, what `.gitignore` excludes, or anything inside a `.git` directory
met below the selected path. No name is given. A folder listing counts links,
hard-linked and special files and unusable names the same way. What a
directory that turned into a gap had counted is taken back with its matches.
Where the walk may not have covered everything, the tool says the counts as "at
least". The counts are an optional field of the two wire answers: an answer that
passed over nothing does not carry it. The wire check refuses a field it does
not know, so this relies on the core and its bridge coming from one build.

A `.gitignore` that changes or goes away while it is read never means that there
are no rules: below the selected path its directory is left out as a gap, and in
the selected directory or above it the search is refused. One that the account
cannot open gives no rules and sets `ScanLimited`.

Explicit exclusions and mandatory path
rules apply before reading content or ignore metadata. The traversal uses the
existing descriptor and no-follow checks; it is not an atomic snapshot of a tree.

`TestSearchService*`, `TestSearchContract*` and `TestSearchPure*` provide pure
regressions. `TestSearchNative*` are disposable filesystem tests and require their
own native execution receipt. These layers do not prove an external MCP route.
