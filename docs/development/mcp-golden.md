# Computer MCP golden transcripts

The observable behaviour of the Computer MCP server
(`apps/desktop/mcp/main.ts`, built as `computer-mcp.cjs`), recorded so that a
replacement can be held to it. The engine on the socket is a script: these files
are not evidence of the Go engine, Codex, the tunnel or an installed app. All
data in them is synthetic. The files are in `tests/fixtures/mcp-golden/`. The
tunnel client is configured with the Go server, `farol computer-mcp`; the
JavaScript one is still built and recorded, and nothing starts it.

The runner is `tests/integration/computer/mcp-golden.test.ts`, with
`tests/fixtures/mcp-golden-harness.ts` (process, socket, record) and
`tests/fixtures/mcp-golden-engine.ts` (the engine's default answers).

## Run and regenerate

```sh
npx vitest run tests/integration/computer/mcp-golden.test.ts

# The engine's own server, built from this tree. The hosted tests run it too.
npx vitest run tests/integration/computer/mcp-golden-engine.test.ts

# Another server: a JSON array, the command (an absolute path) and its first
# arguments. The runner appends --launch-contract <file>.
FAROL_MCP_GOLDEN_SERVER='["/path/to/farol","computer-mcp"]' \
  npx vitest run tests/integration/computer/mcp-golden.test.ts

# Write the files again, from the JavaScript server only. Read the diff: it is
# the change of behaviour.
FAROL_MCP_GOLDEN_UPDATE=1 npx vitest run tests/integration/computer/mcp-golden.test.ts
```

Nothing writes a file without `FAROL_MCP_GOLDEN_UPDATE=1`. Run the whole file:
its last test fails for a golden file that no scenario compares.

The connector root is made under `/private/tmp` (on Linux `/tmp`, which only the
bundle built here accepts as the parent). The server gets
`PATH=/usr/bin:/bin` and no other environment.

## Format

- `tools-list/<set>.json`: the result of `tools/list` for one set of engine
  capabilities; the sets are in the runner (`toolSets`). The order of the tools
  is part of it.
- `sessions/<name>.json`: one record, or records by case name, one server
  process each.
- `failure-words.json`: the `status`, `code` and `message` a model gets for each
  code and outcome the engine can give.

A record holds:

- `input`: what the client did, in order. `{line}` is a JSON line written to
  stdin (`together` marks lines written in one piece), `{text}` a line that is
  not JSON, `{do}` is `end stdin`, a signal or `engine stop`, and
  `{answeredAfter}` is how long the call before it took, as a range.
- `output`: stdout, one value a line.
- `socket`: frames in the order the engine saw them, `from` `server` or
  `engine`. The first two are the hello and its binding. `{raw}` is the size of
  bytes sent that are no frame.
- `log`: the events of `operation.log.append`, in order. Appends and their
  answers are not in `socket`: how events are batched depends on timing.
- `stderr` and `exit`.
- `problems`, never present in a good record: a request that broke the wire's
  sequence (`desktop-call:<nonce>:<1, 2, 3, ...>`, appends included).

Files are compared as JSON values: the order of object keys does not matter,
the order of arrays does. `content[].text` is a string and is compared byte for
byte, so a replacement has to keep the order of keys inside it.

Calls under way at once are answered, and logged, in the order in which the
engine answered them. A closing server gives up the rest in the order in which
they came. The protocol asks for neither, but the records hold both.

## Placeholders

Equal values get equal names inside one record.

| Placeholder       | Stands for                                                  |
| ----------------- | ----------------------------------------------------------- |
| `<UUID_n>`        | a UUID the server made; one the scenario sent stays as sent |
| `<WIRE_n>`        | a wire request ID `desktop-call:<uuid>:<sequence>`          |
| `<ROOT>`          | the connector root                                          |
| `<TOKEN>`         | the token of the launch file                                |
| `<LAUNCH_SHA256>` | the SHA-256 of the launch file's bytes                      |
| `<TIME>`          | a current time in a log event or a writer name              |
| `<DURATION>`      | `durationMs`                                                |
| `<DEADLINE>`      | `deadlineMillis`, when at most 15 s ahead                   |
| `<RUN:unit:n>`    | `unit` repeated `n` times (64 or more)                      |

`{"repeated": "further equal looks"}` in `socket` stands for the equal reads of
a running command between the first and the last one.

## Not covered

- A launch file or folder of another owner: it needs a second user.
- The real engine, and the races only it can make.
- The 30 s limits (a held `computer.member.observe`, a call never answered
  while the process stays open) and the 15 s lease of an effect.
- A `computer.member.leave` that stays busy past its retries, a drain line lost
  to a reader that stops reading, and a failing operations log.
- Server-side bounds reached only by many calls (1024 remembered operation IDs).
- How fast anything is, beyond the ranges of `answeredAfter`.

[Development](README.md)
