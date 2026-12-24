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

// One window of a command's stream as text, or undefined where it holds bytes
// that are no text. A character the window's edge cuts is not such a byte: its
// first bytes wait for the next read, and what is left of one that an offset
// starts inside is passed over. At the end of a finished stream there is no
// next read, and the cut character shows as U+FFFD.
function windowText(
  bytes: Buffer,
  offset: number,
  more: boolean,
): { text: string; length: number } | undefined {
  let start = 0;
  if (offset > 0) while (start < 3 && (bytes[start]! & 0xc0) === 0x80) start++;
  let whole = bytes.length;
  for (let i = bytes.length - 1; i >= start && i >= bytes.length - 3; i--) {
    const byte = bytes[i]!;
    if ((byte & 0xc0) === 0x80) continue;
    const width = byte >= 0xf0 ? 4 : byte >= 0xe0 ? 3 : byte >= 0xc0 ? 2 : 1;
    if (i + width > bytes.length) whole = i;
    break;
  }
  const body = bytes.subarray(start, whole);
  if (body.includes(0) || !isUtf8(body)) return undefined;
  const length = more ? whole : bytes.length;
  return { text: bytes.toString("utf8", start, length), length };
}

const streams = ["stdout", "stderr"] as const;

function commandOutput(source: Fields): { data: Fields; notes: string[] } {
  const data: Fields = { ...source };
  const notes: string[] = [];
  const running = source.state === "running";
  const unread: string[] = [];
  for (const stream of streams) {
    const base64 = source[`${stream}Base64`] as string;
    const offset = Number(source[`${stream}Offset`]);
    const total = Number(source[`${stream}Bytes`]);
    const more = Number(source[`${stream}Next`]) < total;
    const window = windowText(
      Buffer.from(base64, "base64"),
      offset,
      more || running,
    );
    if (window) {
      delete data[`${stream}Base64`];
      data[stream] = window.text;
      data[`${stream}Next`] = String(offset + window.length);
    } else
      notes.push(`${stream} is not text: it is in ${stream}Base64 as bytes.`);
    if (more)
      unread.push(
        `${total - Number(data[`${stream}Next`])} more bytes of ${stream}`,
      );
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
      "How the command ended is not known: do not start it again; say it is unconfirmed.",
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

const edit = "Nothing was changed: ";
const refusals: Readonly<Record<string, string>> = {
  WORKSPACE_EDIT_NO_MATCH: `${edit}an oldText is not in the file as written. Read it again and copy the text.`,
  WORKSPACE_EDIT_NOT_UNIQUE: `${edit}an oldText occurs more than once. Include surrounding lines until it occurs once.`,
  WORKSPACE_EDIT_OVERLAP: `${edit}two edits cover the same text. Merge them.`,
  WORKSPACE_MUTATION_CONFLICT: `${edit}the file is not what expectedSha256 says. Read it again: it may already hold the change.`,
  WORKSPACE_NOT_TEXT: "Not a UTF-8 text file: this tool cannot use it.",
  WORKSPACE_NOT_FOUND:
    "Nothing at this path. List the folder for the exact name.",
  WORKSPACE_SEARCH_TIMEOUT:
    "The search ran out of time and returned nothing. Search a smaller folder.",
};

// A start can be refused ahead of the check for a repeated operation ID, so
// its refusal speaks of this call only.
const notRun =
  "This call ran nothing. An earlier one with the same operationId may have run.";

function nextStep(tool: string, code: string, write: boolean) {
  if (tool === "computer_shell_start")
    return write
      ? `${notRun} A Read only workspace refuses write=true: use write=false, or ask the owner to allow writing.`
      : notRun;
  if (
    tool !== "computer_mutation_read" &&
    code === "COMPUTER_MUTATION_OPERATION_CONFLICT"
  )
    return "This operationId was used before. Read what that did with computer_mutation_read before you change anything.";
  if (tool === "computer_workspace_read" && code === "WORKSPACE_FILE_TOO_LARGE")
    return "Too large to read whole: pass offset and length to read it in pieces.";
  if (
    tool === "computer_workspace_search" &&
    code === "WORKSPACE_INVALID_REQUEST"
  )
    return "The pattern is outside the RE2 subset: write [0-9], [A-Za-z_] or [ \\t] for \\d, \\w, \\s, and drop \\b.";
  return Object.hasOwn(refusals, code) ? refusals[code] : undefined;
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
    notes = [nextStep(tool, String(answer.code), write)];
  else if (answer.status !== "ok" || !data) return answer;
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
