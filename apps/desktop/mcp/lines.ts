import process from "node:process";
import { Transform } from "node:stream";
import { StdioServerTransport } from "@modelcontextprotocol/server/stdio";

// The longest line the tunnel may send. It is the SDK's own bound, past which
// the SDK closes the transport and reads nothing more while the process lives.
const maximumLine = 10 * 1024 * 1024;
type Id = string | number;

// The most of one key or id that is kept.
const token = 256;
const space = new Set([9, 10, 13, 32]);

/** Reads the id of a request as its bytes arrive, holding only that: a member
 * of the request's own object, never of one inside it. */
function requestId() {
  let depth = 0;
  let string = false;
  let escaped = false;
  let broken = false;
  // What may stand next in the request's own object; "end" once it closed.
  let next: "{" | "key" | ":" | "value" | "," | "end" = "{";
  let held: number[] = [];
  let key = "";
  let id: string | undefined;
  const take = (byte: number) => {
    if (held.length <= token) held.push(byte);
  };
  const text = () => Buffer.from(held).toString("utf8");
  const valued = () => {
    if (key === '"id"') id = held.length > token ? undefined : text();
    held = [];
    next = ",";
  };
  const read = (byte: number) => {
    const char = String.fromCharCode(byte);
    if (string) {
      if (depth === 1) take(byte);
      if (escaped) escaped = false;
      else if (char === "\\") escaped = true;
      else if (char === '"') {
        string = false;
        if (depth !== 1) return;
        if (next === "value") return valued();
        key = text();
        held = [];
        next = ":";
      }
      return;
    }
    // A number or a word ends at what follows it.
    const scalar = depth === 1 && next === "value" && held.length > 0;
    if (space.has(byte)) return void (scalar && valued());
    if (scalar && (char === "," || char === "}")) valued();
    if (char === '"') {
      if (depth === 1 && next !== "key" && (next !== "value" || held.length))
        broken = true;
      else if (depth === 0) broken = true;
      else if (depth === 1) take(byte);
      string = true;
    } else if (char === "{" || char === "[") {
      if (depth === 0) {
        if (char !== "{" || next !== "{") broken = true;
        next = "key";
      } else if (depth === 1 && (next !== "value" || held.length))
        broken = true;
      depth++;
    } else if (char === "}" || char === "]") {
      depth--;
      if (depth === 1) valued();
      else if (depth === 0) {
        if (char !== "}" || (next !== "," && next !== "key")) broken = true;
        next = "end";
      } else if (depth < 0) broken = true;
    } else if (depth > 1) return;
    else if (depth === 1 && char === ":" && next === ":") next = "value";
    else if (depth === 1 && char === "," && next === ",") next = "key";
    else if (depth === 1 && next === "value") take(byte);
    else broken = true;
  };
  return {
    feed(bytes: Buffer) {
      for (let at = 0; at < bytes.length && !broken; at++) read(bytes[at]!);
    },
    /** The id of the whole line; undefined where the line or the id is not
     * well formed. */
    id(): Id | undefined {
      if (broken || next !== "end" || id === undefined) return undefined;
      try {
        const value: unknown = JSON.parse(id);
        return typeof value === "string" || Number.isSafeInteger(value)
          ? (value as Id)
          : undefined;
      } catch {
        return undefined;
      }
    },
  };
}

/** Passes whole lines on. One longer than `bound` is dropped whole, and
 * `tooLong` gets its id, where that can be told. */
export function boundedLines(
  tooLong: (id: Id | undefined) => void,
  bound = maximumLine,
): Transform {
  let held: Buffer[] = [];
  let size = 0;
  // Reads the line that is being dropped.
  let dropped: ReturnType<typeof requestId> | undefined;
  return new Transform({
    transform(chunk: Buffer, _encoding, done) {
      for (let from = 0; from < chunk.length;) {
        const at = chunk.indexOf(10, from);
        const part = chunk.subarray(from, at < 0 ? chunk.length : at + 1);
        from += part.length;
        size += part.length;
        if (size <= bound) held.push(part);
        else {
          if (!dropped) {
            dropped = requestId();
            for (const before of held) dropped.feed(before);
            held = [];
          }
          dropped.feed(part);
        }
        if (at < 0) break;
        if (dropped) tooLong(dropped.id());
        else this.push(Buffer.concat(held));
        held = [];
        size = 0;
        dropped = undefined;
      }
      done();
    },
  });
}

/** The tunnel's side of stdio, no line of it past the bound. A longer request
 * is answered with an error where its id can be told, and the next one is
 * served; else `unreadable` is called. */
export function boundedStdio(unreadable: () => void): StdioServerTransport {
  const input = boundedLines((id) => {
    if (id === undefined) return unreadable();
    const message = "The request is larger than 10 MiB.";
    void transport
      .send({ jsonrpc: "2.0", id, error: { code: -32600, message } })
      .catch(unreadable);
  });
  const transport = new StdioServerTransport(input, process.stdout);
  process.stdin.on("error", unreadable);
  process.stdin.pipe(input);
  return transport;
}
