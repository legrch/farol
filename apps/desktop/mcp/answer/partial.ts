// What an answer must say beyond its data: where it stops short and how to read
// on; answers.ts has the words for one that is not ok. Added beside what Go
// said, never in its place, and read by the model on every call: keep it short.
import { isUtf8 } from "node:buffer";
import {
  commandsUnavailable,
  type NativeRefusalReason,
} from "../../ipc/operations/refusal.ts";
import { explainFailure } from "./answers.ts";

type Fields = Record<string, unknown>;
type Answer = {
  readonly status: string;
  readonly code?: unknown;
  readonly message?: unknown;
  readonly data?: unknown;
  readonly nativeRefusalReason?: unknown;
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

// What Git says of a .git file whose repository it cannot open, which is what
// one outside the approved folders looks like to a command. A path in quotes is
// one that the command itself named, with --git-dir or GIT_DIR.
const repositoryElsewhere =
  /^fatal: (?:gitfile does not point to a valid repository|not a git repository): (?!')/mu;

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
  if (
    streams.some((stream) =>
      repositoryElsewhere.test(String(data[stream] ?? "")),
    )
  )
    notes.push(
      "Git could not open the repository that a .git file names. Farol reads only approved folders: if that repository is outside them, the .git file is not broken, so change nothing in it. The owner can add the repository's folder in Setup → Workspaces and check access to it; committing needs Read & write there.",
    );
  if (source.endedLeftRunning)
    notes.push(
      "The command ended with processes of its own still running, and Farol ended them: none of them runs now.",
    );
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

// What a listing or a search met and left out, by kind. Names are not given: the
// read rules do not open a link or a second name of a file.
const kinds = [
  ["links", "link", "links"],
  ["hardLinks", "hard-linked file", "hard-linked files"],
  ["special", "special file", "special files"],
  [
    "unnamed",
    "entry with a name Farol does not take",
    "entries with names Farol does not take",
  ],
  ["tooLarge", "file over 8 MiB", "files over 8 MiB"],
  ["notText", "file that is not UTF-8 text", "files that are not UTF-8 text"],
] as const;

function leftOut(data: Fields): { words: string; one: boolean } | undefined {
  const counts = (data.unshown ?? {}) as Fields;
  const parts = kinds.flatMap(([key, one, many]) => {
    const count = Number(counts[key] ?? 0);
    return count
      ? [{ count, text: `${count} ${count === 1 ? one : many}` }]
      : [];
  });
  const last = parts.pop();
  if (!last) return undefined;
  const head = parts.map((part) => part.text).join(", ");
  return {
    words: head ? `${head} and ${last.text}` : last.text,
    one: !head && last.count === 1,
  };
}

function searchBounds(data: Fields): string {
  const passed = leftOut(data);
  // A search that hit any bound may not have met everything there is to count.
  const floor = data.resultLimited || data.scanLimited ? "at least " : "";
  return [
    data.resultLimited &&
      "Partial: more lines match than are shown. Narrow the pattern or relativePath.",
    data.scanLimited &&
      ((data.unshown as Fields | undefined)?.stoppedEarly
        ? "Partial: the search stopped at its time or size limit before every file. Search a smaller folder."
        : "Partial: not every file was searched. Search a smaller folder; a file over 8 MiB is never searched."),
    passed && `Not searched: ${floor}${passed.words}.`,
    "A folder search skips files .gitignore excludes, binary and non-UTF-8 files, links and excluded paths.",
  ]
    .filter(Boolean)
    .join(" ");
}

// Where an ok answer stops short of what it may be taken for.
function limits(tool: string, data: Fields): (string | undefined)[] {
  if (tool === "computer_workspace_read") return [filePiece(data)];
  if (tool === "computer_workspace_search") return [searchBounds(data)];
  if (tool === "computer_workspace_list") {
    const passed = leftOut(data);
    return [
      data.truncated
        ? "Partial: the folder holds more than is listed here. List a subfolder, search it for text, or find a name with a command."
        : undefined,
      // A listing that stopped at its bound did not look at the rest.
      passed &&
        `${data.truncated ? "At least " : ""}${passed.words} ${passed.one ? "is" : "are"} not shown.`,
    ];
  }
  if (tool === "computer_workspace_bootstrap" && data.complete === false)
    return [
      "Partial: not all instructions that apply are here; what is missing is named.",
    ];
  if (tool === "computer_shell_start")
    return [
      "Started, which is not finished: read it with computer_shell_read by this operationId and handle.",
    ];
  if (tool === "computer_shell_cancel")
    return [
      data.status === "already_terminal"
        ? "The command had already ended, so nothing was cancelled: read its result with computer_shell_read."
        : "The cancel was taken, which does not show that the command ended: read it with computer_shell_read.",
    ];
  if (!tool.startsWith("coding_")) return [];
  const receipt = data.receipt as Fields | undefined;
  const parts = [data, data.result as Fields | undefined];
  return [
    parts.some((part) => part?.observed === false) &&
      "This is the state Farol stored last, not one seen just now.",
    data.resultUnavailable !== undefined &&
      "The result text was not read; the status beside it holds, and calling again is safe.",
    tool === "coding_task_list" &&
      data.next !== undefined &&
      "Partial: more tasks follow: pass next as cursor.",
    tool === "coding_task_stop" &&
      data.ended === false &&
      "The stop was requested, not confirmed: read coding_task_status until the lifecycle ends.",
    tool === "coding_task_operation_read" &&
      receipt?.state === "outcome_unknown" &&
      "What became of this request is not known: do not send it again. The owner can look in the provider's own app.",
  ].map((note) => note || undefined);
}

/** `tool` is the name of the tool whose answer this is; `write` is what a
 * command start asked for. */
export function explainAnswer<T extends Answer>(
  tool: string,
  answer: T,
  {
    write = false,
    resent = false,
    shellRefusal,
  }: {
    write?: boolean;
    resent?: boolean;
    shellRefusal?: NativeRefusalReason | undefined;
  } = {},
): T | (T & { message?: string; data?: Fields }) {
  if (answer.message !== undefined) return answer;
  const data = answer.data as Fields | undefined;
  let notes: (string | undefined)[] = [];
  let shown = data;
  // What a command wrote is told with its state, whatever that state is.
  if (tool === "computer_shell_read" && data) {
    const output = commandOutput(data);
    shown = output.data;
    notes = output.notes;
  } else if (answer.status !== "ok")
    notes = [
      explainFailure(tool, answer.status, String(answer.code), {
        write,
        resent,
        recorded: data !== undefined,
        reason: String(answer.nativeRefusalReason),
      }),
    ];
  else if (data) {
    notes = limits(tool, data);
    if (
      shellRefusal &&
      (tool === "computer_connection_status" ||
        tool === "computer_workspace_catalogue")
    )
      notes.push(commandsUnavailable(shellRefusal));
  }
  const message = notes.filter(Boolean).join(" ");
  return {
    ...answer,
    ...(shown === undefined ? {} : { data: shown }),
    ...(message ? { message } : {}),
  };
}
