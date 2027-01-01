export type UpdateStatus = Readonly<
  | {
      state: "idle" | "checking" | "current" | "failed" | "blocked";
      version: "";
    }
  | { state: "ready"; version: string }
>;

const checkOrder = '{"schema":"farol.desktop-update/1","order":"check"}\n';
const linePattern =
  /^\{"schema":"farol\.desktop-update\/1","state":"(idle|checking|current|ready|failed|blocked)","version":"([0-9.]*)"\}$/u;
const triple = /^(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)\.(?:0|[1-9]\d*)$/u;

function parse(line: string): UpdateStatus | null {
  const match = linePattern.exec(line);
  if (!match) return null;
  const [, state, version] = match;
  if (
    state === "ready" &&
    version &&
    triple.test(version) &&
    version.split(".").every((part) => BigInt(part) <= 18446744073709551615n)
  )
    return { state, version };
  if (version !== "") return null;
  switch (state) {
    case "idle":
    case "checking":
    case "current":
    case "failed":
    case "blocked":
      return { state, version };
    default:
      return null;
  }
}

export function createUpdateChannel(send: (line: string) => boolean) {
  let latest: UpdateStatus | null = null;
  let restart = false;
  const listeners = new Set<(status: UpdateStatus) => void>();
  let line = "";
  let oversized = false;

  function receive(bytes: Uint8Array): void {
    for (const byte of bytes) {
      if (byte !== 10) {
        if (line.length >= 255) oversized = true;
        else line += String.fromCharCode(byte);
        continue;
      }
      const next = oversized ? null : parse(line);
      line = "";
      oversized = false;
      if (!next) continue;
      if (next.state !== "ready") restart = false;
      latest = Object.freeze(next);
      for (const listener of listeners) listener(next);
    }
  }

  return {
    receive,
    status: () => latest,
    subscribe(listener: (status: UpdateStatus) => void) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    // A running check or a staged update answers an order by itself. An order
    // sent then could arrive late and start one check more.
    check: () =>
      latest !== null &&
      ["idle", "current", "failed"].includes(latest.state) &&
      send(checkOrder),
    restarting(wish: boolean) {
      restart = wish && latest?.state === "ready";
    },
    shouldRestart: () => restart && latest?.state === "ready",
  };
}
