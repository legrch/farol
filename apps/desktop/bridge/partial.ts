// What an answer must say beyond its data: where it stops short, how to read
// on, and what to do after a refusal. Added beside what Go said, never in its
// place, and read by the model on every call: keep it short.
import { isUtf8 } from "node:buffer";

type Fields = Record<string, unknown>;
type Answer = {
  readonly status: string;
  readonly code?: unknown;
  readonly message?: unknown;
  readonly data?: unknown;
};

// One window of a command's stream. It is cut at a character's edge, as text
// and as bytes, so the next read does not start inside one; a finished stream
// has no next read, and a character it ends inside shows as U+FFFD. What an
// offset starts with that only continues a character is left out of the text
// and counted. No text: the bytes are not text.
function readWindow(
  bytes: Buffer,
  offset: number,
  more: boolean,
): { length: number; skipped: number; text?: string } {
  let skipped = 0;
  if (offset > 0)
    while (skipped < 3 && (bytes[skipped]! & 0xc0) === 0x80) skipped++;
  let whole = bytes.length;
  for (let i = bytes.length - 1; i >= skipped && i >= bytes.length - 3; i--) {
    const byte = bytes[i]!;
    if ((byte & 0xc0) === 0x80) continue;
    const width = byte >= 0xf0 ? 4 : byte >= 0xe0 ? 3 : byte >= 0xc0 ? 2 : 1;
    if (i + width > bytes.length) whole = i;
    break;
  }
  const length = more ? whole : bytes.length;
  const body = bytes.subarray(skipped, whole);
  return body.includes(0) || !isUtf8(body)
    ? { length, skipped }
    : { length, skipped, text: bytes.toString("utf8", skipped, length) };
}

const streams = ["stdout", "stderr"] as const;

function commandOutput(source: Fields): { data: Fields; notes: string[] } {
  const data: Fields = { ...source };
  const notes: string[] = [];
  const running = source.state === "running";
  // Unconfirmed, and the command's own process has not ended: more may come.
  const perhaps = source.state === "unknown" && source.rootState === "running";
  const unread: string[] = [];
  for (const stream of streams) {
    const bytes = Buffer.from(source[`${stream}Base64`] as string, "base64");
    const offset = Number(source[`${stream}Offset`]);
    const total = Number(source[`${stream}Bytes`]);
    const more = Number(source[`${stream}Next`]) < total;
    const window = readWindow(bytes, offset, more || running || perhaps);
    data[`${stream}Next`] = String(offset + window.length);
    if (window.text === undefined) {
      data[`${stream}Base64`] = bytes
        .subarray(0, window.length)
        .toString("base64");
      notes.push(`${stream} is not text: it is in ${stream}Base64 as bytes.`);
    } else {
      delete data[`${stream}Base64`];
      data[stream] = window.text;
      if (window.skipped)
        notes.push(
          `${stream} starts with ${window.skipped} bytes (0x80 to 0xBF) left out of the text: the rest of a character, or binary data.`,
        );
    }
    if (more)
      unread.push(`${total - offset - window.length} more bytes of ${stream}`);
  }
  if (unread.length)
    notes.unshift(
      `Partial: ${unread.join(" and ")} are not here (64 KiB of each a call). Read on from stdoutNext and stderrNext before saying how the command went.`,
    );
  if (running)
    notes.unshift(
      "Partial: the command is still running. Call computer_shell_read again from stdoutNext and stderrNext.",
    );
  if (source.outputLimitReached)
    notes.push(
      "Farol stopped the command when its output reached 4 MiB; the rest was not kept.",
    );
  if (source.timedOut)
    notes.push(
      "Farol stopped the command at its time limit: it did not finish.",
    );
  if (source.authorityLost)
    notes.push(
      "Farol stopped the command because its access ended: it did not finish.",
    );
  if (source.state === "unknown")
    notes.push(
      source.rootState === "exited"
        ? "The command ended with the exitCode or exitSignal shown; only the end of all it started is not confirmed. Do not start it again."
        : perhaps
          ? "Farol cannot tell how the command stands: it may still be running. Do not start it again; call computer_shell_read again from stdoutNext and stderrNext."
          : "How the command ended is not known: do not start it again; say it is unconfirmed.",
    );
  return { data, notes };
}

function filePiece(data: Fields): string | undefined {
  const page = data.page as
    { offset: string; size: string; nextOffset?: string } | undefined;
  if (!page) return undefined;
  if (page.nextOffset !== undefined)
    return `Partial: bytes ${page.offset} to ${page.nextOffset} of ${page.size}. Read on with offset ${page.nextOffset}.`;
  if (page.offset === "0") return undefined;
  return data.text
    ? `Partial: this piece starts at byte ${page.offset} and runs to the end.`
    : `Nothing at this offset: the file has ${page.size} bytes.`;
}

function searchBounds(data: Fields): string {
  return [
    data.resultLimited &&
      "Partial: more lines match than are shown. Narrow the pattern or relativePath.",
    data.scanLimited &&
      "Partial: not every file was searched. Search a smaller folder.",
    "A folder search skips files .gitignore excludes, binary and non-UTF-8 files, links and excluded paths.",
  ]
    .filter(Boolean)
    .join(" ");
}

const reasons: Readonly<Record<string, string>> = {
  WORKSPACE_EDIT_NO_MATCH:
    "An oldText is not in the file as written. Read it again and copy the text.",
  WORKSPACE_EDIT_NOT_UNIQUE:
    "An oldText occurs more than once. Include surrounding lines until it occurs once.",
  WORKSPACE_EDIT_OVERLAP: "Two edits cover the same text. Merge them.",
  WORKSPACE_MUTATION_CONFLICT:
    "The file already exists or is not what expectedSha256 says. Read it again: it may already hold the change.",
  WORKSPACE_NOT_TEXT: "Not a UTF-8 text file: this tool cannot use it.",
  WORKSPACE_NOT_FOUND:
    "Nothing at this path. List the folder for the exact name.",
  WORKSPACE_SEARCH_TIMEOUT:
    "The search ran out of time and returned nothing. Search a smaller folder.",
};

// A start or a change can be refused ahead of the check that knows its
// operation ID ran before, so a refusal speaks of this call only.
const sentBefore = "if this operationId was sent before, that";
const unstarted = `This call started nothing; ${sentBefore} command may have run: read it with computer_shell_read by its handle.`;
export const maybeChanged = `${sentBefore} change may have been made: read it with computer_mutation_read.`;
// A refused operation ID stays used.
const another = "A corrected call needs a new operationId.";
const changes = new Set(
  ["write", "edit", "remove"].map((kind) => `computer_workspace_${kind}`),
);
// What Go answers to write=true in a Read only workspace.
const readOnly = new Set([
  "AUTHORITY_PATH_DENIED",
  "AUTHORITY_MUTATION_OWNERSHIP_DENIED",
]);

function nextStep(
  tool: string,
  code: string,
  write: boolean,
  recorded: boolean,
) {
  const reason = Object.hasOwn(reasons, code) ? reasons[code] : undefined;
  const stopping =
    code === "COMPUTER_MCP_STOPPING" ? "Farol is stopping." : undefined;
  const start = tool === "computer_shell_start";
  if (start || changes.has(tool)) {
    const spoken = start
      ? unstarted
      : `This call changed nothing; ${maybeChanged}`;
    if (stopping) return `${stopping} ${spoken}`;
    if (code === "COMPUTER_MUTATION_OPERATION_CONFLICT")
      return "This operationId was used before. Read what that did with computer_mutation_read before you change anything.";
    const why = !start
      ? reason
      : write && readOnly.has(code)
        ? "Farol refused writing here. If the workspace is Read only, use write=false, or ask the owner to allow writing."
        : undefined;
    return [spoken, why, another].filter(Boolean).join(" ");
  }
  if (stopping) return stopping;
  // A change read back as refused was not made.
  if (tool === "computer_mutation_read")
    return recorded && reason
      ? `That change was not made. ${reason} ${another}`
      : undefined;
  if (tool === "computer_workspace_read" && code === "WORKSPACE_FILE_TOO_LARGE")
    return "Too large to read whole: pass offset and length to read it in pieces.";
  if (
    tool === "computer_workspace_search" &&
    code === "WORKSPACE_INVALID_REQUEST"
  )
    return "The pattern is outside the RE2 subset: write [0-9], [A-Za-z_] or [ \\t] for \\d, \\w, \\s, and drop \\b.";
  return reason;
}

/** `tool` is the name of the tool whose answer this is; `write` is what a
 * command start asked for. */
export function explainAnswer<T extends Answer>(
  tool: string,
  answer: T,
  write = false,
): T | (T & { message?: string; data?: Fields }) {
  if (answer.message !== undefined) return answer;
  const data = answer.data as Fields | undefined;
  let notes: (string | undefined)[] = [];
  let shown = data;
  if (tool === "computer_shell_read" && data) {
    const output = commandOutput(data);
    shown = output.data;
    notes = output.notes;
  } else if (answer.status === "refused")
    notes = [nextStep(tool, String(answer.code), write, data !== undefined)];
  else if (answer.status !== "ok" || !data) return answer;
  else if (
    tool.startsWith("coding_") &&
    [data, data.result as Fields | undefined].some(
      (part) => part?.observed === false,
    )
  )
    notes = ["This is the state Farol stored last, not one seen just now."];
  else if (tool === "computer_workspace_read") notes = [filePiece(data)];
  else if (tool === "computer_workspace_search") notes = [searchBounds(data)];
  else if (tool === "computer_workspace_list" && data.truncated)
    notes = [
      "Partial: the folder holds more than is listed here. List a subfolder or search it.",
    ];
  const message = notes.filter(Boolean).join(" ");
  return {
    ...answer,
    ...(shown === undefined ? {} : { data: shown }),
    ...(message ? { message } : {}),
  };
}
