// The engine side of one connector socket for adapter tests: real framing, the
// handshake, membership and the operations log. What any other method answers
// is the test's script. No Codex, journal or authority.
import net from "node:net";
import { isDeepStrictEqual } from "node:util";
import {
  Decoder,
  frame,
} from "../../apps/desktop/engine/bridge/channel/frame.ts";
import {
  maxFrameBytes,
  protocolMajor,
  protocolMinor,
  validate,
  type ComputerConnectorBinding,
  type Request,
} from "../../apps/desktop/engine/bridge/wire.ts";

export type Fields = Record<string, unknown>;
/** One answer: data, a refusal or other failure, or none at all. */
export type Scripted =
  | { data: unknown }
  | { code: string; status?: "refused" | "unknown" | "unavailable" }
  | "cut"
  | "hold";
export type ConnectorEngine = Readonly<{
  /** Operations log rows the adapter sent. */
  rows: readonly unknown[];
  /** How many connections were admitted. */
  connections(): number;
  /** The methods asked for, the waiting read of a member aside. */
  asked: readonly string[];
  /** A Stop: the waiting read of every member says so. */
  stop(): void;
  close(): Promise<void>;
}>;

export async function serveConnector(
  socketPath: string,
  binding: ComputerConnectorBinding,
  token: string,
  methods: readonly string[],
  answer: (
    method: string,
    body: Fields,
    operationId: string | undefined,
  ) => Scripted,
): Promise<ConnectorEngine> {
  const rows: unknown[] = [];
  const sockets = new Set<net.Socket>();
  let admitted = 0;
  let stopping = false;
  const asked: string[] = [];
  const observing = new Set<() => void>();

  function serve(socket: net.Socket): void {
    const context = {
      profileId: binding.profileId,
      backendGeneration: binding.backendGeneration,
    };
    const decoder = new Decoder();
    const waits = new Set<NodeJS.Timeout>();
    let bound = false;
    const send = (value: unknown) => {
      if (!socket.destroyed) socket.write(frame(value));
    };
    const receive = (value: unknown): void => {
      if (!bound) {
        if (!isDeepStrictEqual(value, { binding, token })) {
          socket.destroy();
          return;
        }
        bound = true;
        admitted++;
        send(binding);
        return;
      }
      if (!validate("Request", value)) {
        socket.destroy();
        return;
      }
      const { id, method, params } = value as Request;
      const body = params.body as Fields;
      const operationId = params.operationId;
      const reply = (out: Exclude<Scripted, "cut" | "hold">) =>
        send({
          jsonrpc: "2.0",
          id,
          result: {
            requestId: id,
            context,
            ...(operationId === undefined ? {} : { operationId }),
            ...("code" in out
              ? { status: out.status ?? "refused", code: out.code }
              : { status: "ok", data: out.data }),
          },
        });
      if (method === "core.handshake")
        return reply({
          data: {
            protocolMajor,
            protocolMinor,
            maxFrameBytes,
            buildId: binding.buildId,
            ...context,
            capabilities: [
              "operation.log.append",
              "operation.log.labels",
              "operation.log.flush",
              ...methods,
            ],
          },
        });
      if (!isDeepStrictEqual(params.context, context)) {
        socket.destroy();
        return;
      }
      if (method !== "computer.member.observe") asked.push(method);
      if (method === "computer.member.observe") {
        // Go holds this read for five seconds, or until a Stop.
        const say = () => {
          observing.delete(say);
          clearTimeout(wait);
          reply({ data: { stopping } });
        };
        const wait = setTimeout(say, 5000);
        waits.add(wait);
        observing.add(say);
        return;
      }
      if (method.startsWith("computer.member.")) return reply({ data: {} });
      if (method === "operation.log.labels")
        return reply({ data: { workspaces: [], saved: true } });
      if (method === "operation.log.flush")
        return reply({ data: { saved: true, drained: true } });
      if (method === "operation.log.append") {
        const entries = body.entries as unknown[];
        rows.push(...entries);
        return reply({
          data: { entries: entries.map(() => "kept"), saved: true },
        });
      }
      const out = answer(method, body, operationId);
      if (out === "cut") socket.destroy();
      else if (out !== "hold") reply(out);
    };
    sockets.add(socket);
    socket.on("data", (bytes) => decoder.push(bytes, receive));
    socket.on("error", () => socket.destroy());
    socket.on("close", () => {
      sockets.delete(socket);
      for (const wait of waits) clearTimeout(wait);
    });
  }

  const server = net.createServer(serve);
  await new Promise<void>((resolve, reject) => {
    server.once("error", reject);
    server.listen(socketPath, resolve);
  });
  return {
    rows,
    connections: () => admitted,
    stop: () => {
      stopping = true;
      for (const say of [...observing]) say();
    },
    asked,
    close: () =>
      new Promise<void>((resolve) => {
        for (const socket of sockets) socket.destroy();
        server.close(() => resolve());
      }),
  };
}
