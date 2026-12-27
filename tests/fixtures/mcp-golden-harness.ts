// One server process on a connector root and a scripted engine on its socket,
// and the record of everything that passed: stdin, stdout, the frames of the
// socket in both directions, stderr and the exit. See
// docs/development/mcp-golden.md for the format of the record.
import { spawn, type ChildProcessWithoutNullStreams } from "node:child_process";
import fs from "node:fs";
import net from "node:net";
import path from "node:path";
import { Decoder, frame } from "../../apps/desktop/bridge/frame.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
} from "../../apps/desktop/bridge/wire.ts";
import { connectorRoot } from "./computer-mcp-process.ts";
import { answerData, challenge, sha256 } from "./mcp-golden-engine.ts";

export type Fields = Record<string, unknown>;
export type Reply =
  | { data: unknown }
  | {
      code: string;
      status?: "refused" | "unknown" | "unavailable" | "unsupported";
      refusalReason?: string;
      nativeRefusalReason?: string;
      data?: unknown;
    }
  /** Bytes as they are, in place of a frame. */
  | { raw: Buffer }
  | "cut"
  | "hold";
export type Asked = Readonly<{
  method: string;
  body: Fields;
  operationId: string | undefined;
  reply(out: Reply): void;
}>;
export type Script = (asked: Asked) => Reply | undefined;

export type Options = Readonly<{
  capabilities?: readonly string[];
  script?: Script;
  /** Changes the launch file before the server reads it. */
  launch?: (value: Fields) => void;
  /** Answers the hello with these frames in place of the binding. */
  refuseHello?: boolean;
  /** No engine listens on the socket. */
  offline?: boolean;
  /** The server's arguments, once the launch file is written; it may change
   * the file and what is around it first. */
  args?: (launch: string) => readonly string[];
}>;

export type Command = readonly [string, ...string[]];

const logAppend = "operation.log.append";
const uuid = /[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/gu;
const wireId = new RegExp(`desktop-call:${uuid.source}:\\d+`, "gu");

type Frame = { from: "server" | "engine"; frame: unknown };

export type Session = Awaited<ReturnType<typeof startSession>>;

export async function startSession(
  cleanup: (() => unknown)[],
  server: Command,
  options: Options = {},
) {
  const input: Fields[] = [];
  const output: unknown[] = [];
  const socket: Frame[] = [];
  const entries: unknown[] = [];
  const writers = new Set<string>();
  const problems: string[] = [];
  let stderr = "";
  let exit: { code: number | null; signal: string | null } | undefined;

  const waiting = new Set<() => void>();
  const moved = () => {
    for (const look of [...waiting]) look();
  };
  /** Settles once `found` gives a value; asked again after everything heard. */
  function until<T>(
    what: string,
    found: () => T | undefined,
    ms = 20_000,
  ): Promise<T> {
    return new Promise((resolve, reject) => {
      const timer = setTimeout(() => {
        waiting.delete(look);
        reject(
          new Error(
            `no ${what}; stderr ${JSON.stringify(stderr)}, exit ${JSON.stringify(exit)}, problems ${problems.join(" ")}`,
          ),
        );
      }, ms);
      const look = () => {
        const value = found();
        // Nothing more is heard from a process that ended.
        if (value === undefined && exit) {
          clearTimeout(timer);
          waiting.delete(look);
          return reject(
            new Error(
              `no ${what}: exit ${exit.code ?? exit.signal}, stderr ${JSON.stringify(stderr)}`,
            ),
          );
        }
        if (value === undefined) return;
        clearTimeout(timer);
        waiting.delete(look);
        resolve(value);
      };
      waiting.add(look);
      look();
    });
  }

  let parties: { binding: Fields; execution: Fields };
  let token = "";
  const observing = new Set<() => void>();
  let stopping = false;
  const sockets = new Set<net.Socket>();

  function serve(connection: net.Socket, binding: Fields): void {
    const context = {
      profileId: binding.profileId,
      backendGeneration: binding.backendGeneration,
    };
    const decoder = new Decoder();
    let bound = false;
    let nonce = "";
    let sequence = 0;
    const write = (value: unknown, record = true) => {
      if (record) socket.push({ from: "engine", frame: value });
      if (!connection.destroyed) connection.write(frame(value));
      moved();
    };
    const receive = (value: unknown): void => {
      const request = value as {
        id: string;
        method: string;
        params: { body: Fields; operationId?: string };
      };
      if (!bound) {
        bound = true;
        socket.push({ from: "server", frame: value });
        if (options.refuseHello) return void connection.destroy();
        return write(binding);
      }
      const { id, method, params } = request;
      // The engine refuses a replay or a gap: the sequence is part of the wire.
      const [, stream, number] = id.split(":");
      nonce ||= stream!;
      if (stream !== nonce || Number(number) !== ++sequence)
        problems.push(`request ${method} breaks the sequence: ${id}`);
      const logged = method === logAppend;
      if (!logged) socket.push({ from: "server", frame: value });
      const { body, operationId } = params;
      let answered = false;
      const reply = (out: Reply) => {
        if (out === "hold") return;
        if (answered) return;
        answered = true;
        if (out === "cut") return void connection.destroy();
        if ("raw" in out) {
          socket.push({ from: "engine", frame: { raw: out.raw.length } });
          return void connection.write(out.raw);
        }
        const { status, ...rest } = "code" in out ? out : { status: undefined };
        write(
          {
            jsonrpc: "2.0",
            id,
            result: {
              requestId: id,
              context,
              ...(operationId === undefined ? {} : { operationId }),
              ...("code" in out
                ? { status: status ?? "refused", ...rest }
                : { status: "ok", data: out.data }),
            },
          },
          !logged,
        );
      };
      if (logged) {
        writers.add(String(body.writer));
        const events = body.entries as unknown[];
        entries.push(...events);
        if (body.diagnostics)
          entries.push({ diagnostics: body.diagnostics as unknown });
        reply({
          data: { entries: events.map(() => "kept"), saved: true },
        });
        return moved();
      }
      const scripted = options.script?.({ method, body, operationId, reply });
      moved();
      if (scripted !== undefined) return reply(scripted);
      switch (method) {
        case "core.handshake":
          return reply({
            data: {
              protocolMajor,
              protocolMinor,
              maxFrameBytes,
              buildId: binding.buildId,
              ...context,
              capabilities: [
                logAppend,
                "operation.log.labels",
                "operation.log.flush",
                ...(options.capabilities ?? []),
              ],
            },
          });
        case "computer.member.join":
        case "computer.member.leave":
          return reply({ data: {} });
        case "computer.member.observe": {
          // Held until a Stop: the server's own limit is 30 s.
          const say = () => {
            observing.delete(say);
            reply({ data: { stopping: true } });
          };
          observing.add(say);
          if (stopping) say();
          return;
        }
        case "operation.log.labels":
          return reply({ data: { workspaces: [], saved: true } });
        case "operation.log.flush":
          return reply({ data: { saved: true, drained: true } });
        default:
          return reply({
            data: answerData(method, body, operationId, parties),
          });
      }
    };
    sockets.add(connection);
    connection.on("data", (bytes) => decoder.push(bytes, receive));
    connection.on("error", () => connection.destroy());
    connection.on("close", () => sockets.delete(connection));
  }

  const { launch } = await connectorRoot(
    cleanup,
    async (socketPath, binding, secret) => {
      token = secret;
      const listener = net.createServer((connection) =>
        serve(connection, { ...binding }),
      );
      if (!options.offline)
        await new Promise<void>((resolve, reject) => {
          listener.once("error", reject);
          listener.listen(socketPath, resolve);
        });
      return {
        close: () =>
          new Promise<void>((resolve) => {
            for (const connection of sockets) connection.destroy();
            listener.close(() => resolve());
          }),
      };
    },
  );
  const value = JSON.parse(fs.readFileSync(launch, "utf8")) as Fields & {
    opened: { endpoint: { binding: Fields }; execution: Fields };
  };
  value.challengeSha256 = sha256(challenge);
  options.launch?.(value);
  parties = {
    binding: value.opened.endpoint.binding,
    execution: value.opened.execution,
  };
  fs.writeFileSync(launch, JSON.stringify(value));
  const launchSha256 = sha256(JSON.stringify(value));
  const directory = path.dirname(launch);

  let child: ChildProcessWithoutNullStreams | undefined;
  const run = (args: readonly string[]) => {
    const [command, ...first] = server;
    child = spawn(command, [...first, ...args], {
      env: { PATH: "/usr/bin:/bin" },
      stdio: ["pipe", "pipe", "pipe"],
    });
    cleanup.push(() => child!.kill("SIGKILL"));
    child.stdin.on("error", () => {});
    let held: Buffer[] = [];
    child.stdout.on("data", (bytes: Buffer) => {
      let from = 0;
      for (let at; (at = bytes.indexOf(10, from)) >= 0; from = at + 1) {
        const line = Buffer.concat([
          ...held,
          bytes.subarray(from, at),
        ]).toString("utf8");
        held = [];
        try {
          output.push(JSON.parse(line));
        } catch {
          output.push({ notJson: line });
        }
      }
      if (from < bytes.length) held.push(bytes.subarray(from));
      moved();
    });
    child.stderr.on("data", (bytes) => {
      stderr += String(bytes);
      moved();
    });
    child.on("close", (code, signal) => {
      if (held.length)
        output.push({ unfinished: Buffer.concat(held).toString("utf8") });
      exit = { code, signal };
      moved();
    });
  };
  run(options.args?.(launch) ?? ["--launch-contract", launch]);

  const line = (text: string) => {
    let said: unknown;
    try {
      said = JSON.parse(text);
    } catch {
      said = undefined;
    }
    input.push(said === undefined ? { text } : { line: said });
    child!.stdin.write(text + "\n");
  };
  const send = (message: Fields) =>
    line(JSON.stringify({ jsonrpc: "2.0", ...message }));
  /** Writes several messages at once, so that they arrive together. */
  const together = (...messages: readonly Fields[]) => {
    const whole = messages.map((message) => ({ jsonrpc: "2.0", ...message }));
    for (const line of whole) input.push({ line, together: true });
    child!.stdin.write(
      whole.map((line) => JSON.stringify(line) + "\n").join(""),
    );
  };
  const answer = (id: unknown, ms?: number) =>
    until(
      `answer to ${String(id)}`,
      () => output.find((said) => (said as Fields).id === id) as Fields,
      ms,
    );
  let next = 0;
  const request = async (method: string, params?: Fields, ms?: number) => {
    const id = ++next;
    send({ id, method, ...(params ? { params } : {}) });
    return answer(id, ms);
  };
  const initialize = async (protocolVersion = "2025-06-18") => {
    const out = await request("initialize", {
      protocolVersion,
      capabilities: {},
      clientInfo: { name: "golden", version: "1" },
    });
    send({ method: "notifications/initialized" });
    return out;
  };
  const asked = (method: string, times = 1) =>
    until(`${times} ${method}`, () => {
      const found = socket.filter(
        (item) =>
          item.from === "server" &&
          (item.frame as { method?: string }).method === method,
      );
      return found.length >= times ? found[times - 1] : undefined;
    });

  return {
    launch,
    directory,
    input,
    send,
    line,
    together,
    output,
    request,
    initialize,
    answer,
    asked,
    /** Sends one call and waits for its answer. */
    call: (name: string, args: Fields = {}, ms?: number) =>
      request("tools/call", { name, arguments: args }, ms),
    /** Sends one call and answers with its id at once. */
    start(name: string, args: Fields = {}): number {
      const id = ++next;
      send({
        id,
        method: "tools/call",
        params: { name, arguments: args },
      });
      return id;
    },
    /** Waits until the operations log holds that many events. */
    logged: (count: number) =>
      until(`${count} log events`, () =>
        entries.length >= count ? true : undefined,
      ),
    note(what: Fields): void {
      input.push(what);
    },
    end(): void {
      input.push({ do: "end stdin" });
      child!.stdin.end();
    },
    signal(signal: "SIGTERM" | "SIGINT"): void {
      input.push({ do: signal });
      child!.kill(signal);
    },
    stop(): void {
      input.push({ do: "engine stop" });
      stopping = true;
      for (const say of [...observing]) say();
    },
    exited: () => until("exit", () => exit),
    /** The record, with what varies from run to run named. */
    async record(): Promise<Fields> {
      await until("exit", () => exit);
      return normalise(
        {
          input,
          socket: collapseLooks(socket),
          log: entries,
          output,
          stderr,
          exit,
          ...(problems.length ? { problems } : {}),
          ...(writers.size > 1 ? { writers: writers.size } : {}),
        },
        [
          [directory, "<ROOT>"],
          [token, "<TOKEN>"],
          [launchSha256, "<LAUNCH_SHA256>"],
        ],
        // What the scenario sends stays as it is.
        new Set(JSON.stringify(input).match(uuid) ?? []),
      );
    },
  };
}

/** A command that runs is looked at again and again, as often as time allows:
 * of equal looks in a row only the first and the last are kept. */
function collapseLooks(frames: readonly Frame[]): unknown[] {
  const looks: unknown[] = [];
  const masked = (at: number) => {
    const [ask, told] = [frames[at], frames[at + 1]];
    const method = (ask?.frame as { method?: string } | undefined)?.method;
    return method === "computer.process.read" && told?.from === "engine"
      ? JSON.stringify([ask, told]).replace(wireId, "*").replace(uuid, "*")
      : undefined;
  };
  for (let at = 0; at < frames.length;) {
    const first = masked(at);
    let count = 1;
    while (first !== undefined && masked(at + 2 * count) === first) count++;
    if (first === undefined) {
      looks.push(frames[at]);
      at++;
      continue;
    }
    looks.push(frames[at], frames[at + 1]);
    if (count > 2) looks.push({ repeated: "further equal looks" });
    if (count > 1)
      looks.push(frames[at + 2 * count - 2], frames[at + 2 * count - 1]);
    at += 2 * count;
  }
  return looks;
}

/** A run of 64 or more repeats of one unit of at most 4 characters, written as
 * its unit and count: a byte-exact record of megabytes stays readable. A
 * pattern with a back-reference overflows the stack on such a string. */
function runs(value: string): string {
  if (value.length < 64) return value;
  let out = "";
  let kept = 0;
  for (let at = 0; at < value.length;) {
    let unit = 0;
    let count = 0;
    for (let size = 1; size <= 4 && count < 64; size++) {
      let end = at + size;
      while (end < value.length && value[end] === value[end - size]) end++;
      unit = size;
      count = Math.floor((end - at) / size);
    }
    if (count < 64) {
      at++;
      continue;
    }
    out += value.slice(kept, at);
    out += `<RUN:${value.slice(at, at + unit)}:${count}>`;
    at += unit * count;
    kept = at;
  }
  return out + value.slice(kept);
}

function normalise(
  record: Fields,
  fixed: readonly (readonly [string, string])[],
  kept: ReadonlySet<string>,
): Fields {
  const names = new Map<string, string>();
  const named = (kind: string, value: string) => {
    let name = names.get(value);
    if (!name) {
      const count = [...names.values()].filter((other) =>
        other.startsWith(`<${kind}_`),
      ).length;
      names.set(value, (name = `<${kind}_${count + 1}>`));
    }
    return name;
  };
  const now = Date.now();
  const text = (value: string) => {
    let out = value;
    for (const [from, to] of fixed) out = out.replaceAll(from, to);
    return runs(
      out
        .replace(wireId, (id) => named("WIRE", id))
        // The log's writer name: its start time and a UUID.
        .replace(/\b\d{13}-(?=[0-9a-f]{8}-)/gu, "<TIME>-")
        .replace(uuid, (id) => (kept.has(id) ? id : named("UUID", id))),
    );
  };
  const walk = (value: unknown, key: string): unknown => {
    if (key === "deadlineMillis") {
      const left = Number(value) - now;
      // An effect names a deadline about 15 s ahead of when it was sent.
      return left > -30_000 && left <= 15_000 ? "<DEADLINE>" : value;
    }
    if (
      (key === "at" || key === "requestedAt") &&
      typeof value === "number" &&
      Math.abs(now - value) < 600_000
    )
      return "<TIME>";
    if (key === "durationMs" && typeof value === "number") return "<DURATION>";
    if (typeof value === "string") return text(value);
    if (Array.isArray(value)) return value.map((item) => walk(item, ""));
    if (value && typeof value === "object")
      return Object.fromEntries(
        Object.entries(value).map(([name, item]) => [name, walk(item, name)]),
      );
    return value;
  };
  return walk(record, "") as Fields;
}
