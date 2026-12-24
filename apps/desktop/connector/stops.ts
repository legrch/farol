import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { ConnectionReply } from "../bridge/connection";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";

// Whether the owner still waits for the connector to stop. A Go core started in
// place of a lost one reads only what the lost one recorded, so a Stop, or a
// change that stops the connector, that never got its answer is known here
// alone. The settings may still name a running connector then, and any later
// start would give it back. So the next core is asked for a Stop of its own,
// which goes only the safe way: it records that nothing is to be resumed. Until
// one is done no core resumes, and a Quit is not confirmed, which tells the next
// run of the app the same.

/** Their done answer is what the owner wants of the connector now. */
const SETTLES: ReadonlySet<unknown> = new Set([
  "connector.stop",
  "connector.start",
  "connector.repair",
  "connector.save-and-connect",
]);

const UNCONFIRMED = "CONNECTOR_STOP_UNCONFIRMED";
/** Go stopped what ran, over settings that it resumes nothing from. */
const UNKNOWN_SETTINGS = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN";

export function createConnectorStops(
  changesAuthority: (kind: string) => boolean,
  engine: () => Readonly<{ backendAvailable: boolean }> | null,
) {
  // Each command that stops the connector, until its answer says it is done.
  const open = new Set<Readonly<{ kind?: unknown; workspaceId?: unknown }>>();
  // Those that are still asked.
  const asked = new Set<Promise<unknown>>();

  function asking<T>(work: Promise<T>): Promise<T> {
    const over = () => void asked.delete(work);
    asked.add(work);
    work.then(over, over);
    return work;
  }

  const stops = (kind: unknown): boolean =>
    kind === "connector.stop" ||
    kind === "connector.configure" ||
    kind === "connector.save-and-connect" ||
    (typeof kind === "string" && changesAuthority(kind));

  return Object.freeze({
    /** No command that stops the connector is without a done answer. */
    answered: () => open.size === 0,
    /** One that did not end cleanly may have left a Stop without an answer. */
    previousRun: (clean: boolean): void => {
      if (!clean) open.add({ kind: "connector.stop" });
    },
    /** Asks a core for a Stop of its own while one has no done answer. */
    settle: async (
      stop: () => Promise<Pick<ConnectionReply<unknown>, "status" | "code">>,
    ): Promise<void> => {
      const before = [...open];
      if (before.length === 0) return;
      const { status, code } = await asking(stop());
      if (status === "done" || code === UNKNOWN_SETTINGS)
        for (const earlier of before) open.delete(earlier);
    },
    /** For Quit: waits for those still asked, and rejects while one is open. */
    ended: async (): Promise<void> => {
      await Promise.allSettled([...asked]);
      if (open.size > 0) throw new Error(UNCONFIRMED);
    },
    /**
     * What the launch says of the connector besides what the app started with.
     * A core in place of a lost one takes it over where it ran under that one.
     * While a Stop is open no look of Go gives it back, now or later.
     */
    launch: (
      ran: boolean,
    ): Readonly<{ successor?: true; previousRunClean?: false }> => {
      if (open.size > 0) return { previousRunClean: false };
      return ran ? { successor: true } : {};
    },
    /** Every product command passes here with its answer. */
    around: async (
      value: unknown,
      run: () => Promise<ProductConfigurationResult>,
    ): Promise<ProductConfigurationResult> => {
      const { kind, workspaceId } = (value ?? {}) as Readonly<
        Record<string, unknown>
      >;
      const before = [...open];
      const wish = { kind, workspaceId };
      const core = engine();
      if (stops(kind)) open.add(wish);
      const result = await (open.has(wish) ? asking(run()) : run());
      if (result.ok) {
        open.delete(wish);
        for (const earlier of before)
          if (
            SETTLES.has(kind) ||
            (earlier.kind === kind && earlier.workspaceId === workspaceId)
          )
            open.delete(earlier);
      }
      // Where the engine was lost before the answer nobody else knows of it, and
      // a command done since then may have taken it for one that has ended.
      else if (
        stops(kind) &&
        mappedOperationOutcome(result.error) === "unknown" &&
        !core?.backendAvailable
      )
        open.add(wish);
      // A Stop that was not done is still wanted, also one refused because the
      // engine was not there. A refused change was not made. One that an engine
      // which lives answers as unknown stays that engine's own to restrict.
      else if (kind !== "connector.stop") open.delete(wish);
      return result;
    },
  });
}

export type ConnectorStops = ReturnType<typeof createConnectorStops>;
