import process from "node:process";
import { Transform } from "node:stream";
import { StdioServerTransport } from "@modelcontextprotocol/server/stdio";

// The longest line the tunnel may send. It is the SDK's own bound, past which
// the SDK closes the transport and reads nothing more while the process lives.
const maximumLine = 10 * 1024 * 1024;
// A request names its id after its plain first members, or as its last one.
const first = /^\{(?:"[^"\\]*":"[^"\\{}]*",)*"id":(-?\d+|"[^"\\]*")[,}]/u;
const last = /,"id":(-?\d+|"[^"\\]*")\}\r?\n$/u;

type Id = string | number;

/** Passes whole lines on. One longer than `bound` is dropped whole, and
 * `tooLong` gets its id, where that can be told. */
export function boundedLines(
  tooLong: (id: Id | undefined) => void,
  bound = maximumLine,
): Transform {
  let held: Buffer[] = [];
  let size = 0;
  // The start and the end of a line that is being dropped.
  let head: string | undefined;
  let tail = Buffer.alloc(0);
  return new Transform({
    transform(chunk: Buffer, _encoding, done) {
      for (let from = 0; from < chunk.length;) {
        const at = chunk.indexOf(10, from);
        const part = chunk.subarray(from, at < 0 ? chunk.length : at + 1);
        from += part.length;
        size += part.length;
        tail = Buffer.concat([tail, part.subarray(-256)]).subarray(-256);
        if (size <= bound) held.push(part);
        else {
          head ??= Buffer.concat([...held, part]).toString("utf8", 0, 1024);
          held = [];
        }
        if (at < 0) break;
        if (head === undefined) this.push(Buffer.concat(held));
        else {
          const id = (first.exec(head) ?? last.exec(tail.toString()))?.[1];
          tooLong(id === undefined ? undefined : (JSON.parse(id) as Id));
        }
        held = [];
        size = 0;
        head = undefined;
        tail = Buffer.alloc(0);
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
