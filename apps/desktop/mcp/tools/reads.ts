// The tools that find and read approved workspaces.
import { z } from "zod";
import {
  annotations,
  BootstrapInputSchema,
  ListInputSchema,
  ReadInputSchema,
  SearchInputSchema,
} from "../answer/inputs.ts";
import { operationTarget } from "../answer/target.ts";
import type { ToolContext } from "./context.ts";

export function registerDiscoveryTools({
  server,
  run,
  options,
  bridge,
  identity,
}: ToolContext): void {
  server.registerTool(
    "computer_workspace_catalogue",
    {
      title: "Find available workspaces",
      description: `Find exact task-accessible workspace IDs and approved roots in one Go catalogue operation. Call without arguments; do not guess IDs or roots. This bounded catalogue does not read file contents or grant authority. ${options.shellRefusal ? "It does not say which workspaces are Read only. It reports when Commands are on but unavailable." : "It does not say which workspaces are Read only, or whether the owner has Commands on: a call that needs more is refused and says so."} ${options.mutations ? "This connector supports catalogue, bootstrap, list, read, search and bounded mutations." : "This connector supports catalogue, bootstrap, list, read and search; writes are unavailable."} ${options.processes ? "Shell start/read/cancel uses the same Go owner." : "Shell tools are unavailable."} ${[options.codexRead && "The selected Codex turn has a read-only history tool.", options.handoff && "Coding tasks have their own coding_ tools."].filter(Boolean).join(" ") || "Task tools are unavailable."}`,
      inputSchema: z.strictObject({}),
      annotations,
    },
    async (_input, ctx) =>
      run(
        {
          source: "ChatGPT",
          kind: "computer_workspace_catalogue",
          target: operationTarget({}), // Discovery spans the catalogue rather than one workspace target.
        },
        ctx.mcpReq.signal,
        (call) => bridge.catalogue(identity(call), call),
      ),
  );
  server.registerTool(
    "computer_workspace_bootstrap",
    {
      title: "Discover approved workspace instructions",
      description:
        "Read applicable root-to-directory AGENTS.md in one Go bootstrap operation under existing authority. Returns approved root identity, scope, precedence, coverage and explicit missing/unavailable instructions. At most 64 KiB of instructions in all: a file past that is named as unavailable. complete=false means instruction coverage is partial. Instructions never grant authority; this does not inspect unrelated descendants or ancestors outside the approved scope.",
      inputSchema: BootstrapInputSchema,
      annotations,
    },
    async (input, ctx) =>
      run(
        {
          source: "ChatGPT",
          kind: "computer_workspace_bootstrap",
          target: operationTarget(input),
        },
        ctx.mcpReq.signal,
        (call) => bridge.bootstrap({ ...identity(call), ...input }, call),
      ),
  );
}

export function registerReadTools({
  server,
  run,
  bridge,
  identity,
}: ToolContext): void {
  server.registerTool(
    "computer_workspace_list",
    {
      title: "List approved workspace files",
      description:
        "List one approved directory through Go, bounded to 500 entries. Names ending in / are folders; links, hard-linked and special files are not listed, and the message counts them. truncated=true is a partial listing, including when entries is empty. No recursive search, writes, commands or authority grants.",
      inputSchema: ListInputSchema,
      annotations,
    },
    async (input, ctx) =>
      run(
        {
          source: "ChatGPT",
          kind: "computer_workspace_list",
          target: operationTarget(input),
        },
        ctx.mcpReq.signal,
        (call) => bridge.list({ ...identity(call), ...input }, call),
      ),
  );
  server.registerTool(
    "computer_workspace_read",
    {
      title: "Read an approved workspace file",
      description:
        "Read one approved text file through Go. Whole reads are bounded to 256 KiB and include a raw-byte sha256. Either offset or length requests a byte window: offset defaults to 0, length to 65536, with length from 4 to 262144. Window page offsets and sizes are decimal strings; absent page.nextOffset means the last page. A window's fileSha256 is of the whole file, of which you saw a part: use it to edit or remove, not to replace; text leaves out a leading byte-order mark, which byteOrderMark: true reports and written content keeps by beginning with U+FEFF. No writes, shell or additional authority. Request abort suppresses disclosure but does not prove backend cancellation.",
      inputSchema: ReadInputSchema,
      annotations,
    },
    async ({ workspaceId, relativePath, offset, length }, ctx) =>
      run(
        {
          source: "ChatGPT",
          kind: "computer_workspace_read",
          target: operationTarget({ workspaceId, relativePath }),
        },
        ctx.mcpReq.signal,
        (call) =>
          bridge.read(
            {
              ...identity(call),
              workspaceId,
              relativePath,
              // The current wire uses a uint64 decimal offset and uint32 length.
              ...(offset === undefined && length === undefined
                ? {}
                : {
                    range: {
                      offset: String(offset ?? 0),
                      length: length ?? 65536,
                    },
                  }),
            },
            call,
          ),
      ),
  );
}

export function registerSearchTool({
  server,
  run,
  bridge,
  identity,
}: ToolContext): void {
  server.registerTool(
    "computer_workspace_search",
    {
      title: "Search approved workspace text",
      description:
        "Search text in one approved workspace subtree through the selected Go owner. Accepts a conservative RE2 subset, not full Python regex: Python-only constructs and shorthand escapes such as \\w, \\d, \\s and \\b are refused as WORKSPACE_INVALID_REQUEST, with no fallback. Patterns are bounded to 4096 UTF-8 bytes. A repetition (*, +, ?, {n}) may not hold another one or alternatives (as in (a+)+ or (ab|cd)+), alternatives may not hold a repetition (as in https?|ftp), and two repetitions may not stand side by side (as in a+b+). Matching is line by line. Files over 8 MiB are not searched, and one call reads at most 64 MiB and runs about 5 seconds; scanLimited says so. Returns at most 100 matches with workspace-relative paths, one-based decimal-string line numbers and excerpts of at most 500 Unicode scalars. Per-match truncated, resultLimited and scanLimited are independent; empty limited results do not prove absence or complete coverage. No writes, commands, network or additional authority. Request abort suppresses disclosure but does not prove backend cancellation. A folder search skips files .gitignore excludes, binary and non-UTF-8 files, links and excluded paths, so no match is not proof of absence; put an ignored file or folder in relativePath to search it (in a named folder, narrower rules such as *.log still apply). The message counts the links and the hard-linked, special, non-text and oversized files it passed over, not what .gitignore or an exclusion removed.",
      inputSchema: SearchInputSchema,
      annotations,
    },
    async (input, ctx) =>
      run(
        {
          source: "ChatGPT",
          kind: "computer_workspace_search",
          target: operationTarget(input),
        },
        ctx.mcpReq.signal,
        (call) => bridge.search({ ...identity(call), ...input }, call),
      ),
  );
}
