import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import type { ConnectionReply, ConnectionSeen } from "../bridge/connection";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";

// Whether the owner still waits for the connector to stop. A Go core started in
// place of a lost one reads only what the lost one recorded, so a Stop, or a
// change that stops the connector, that never got its answer is known here
// alone. The settings may still name a running connector then, and any later
// start would give it back. So the next core is asked for a Stop of its own,
// which goes only the safe way: it records that nothing is to be resumed. Until
// one is done no core resumes, and a Quit is not confirmed, which tells the next
// run of the app the same. A Stop that waits for an earlier client is done by
// Go itself once that client is gone, which the state it shows says.
//
// A change of what ChatGPT may reach is known here alone too, where its engine
// was lost before the answer: what it was to take away may still be saved. The
// next engine then serves nothing until the owner's next change.

/** Their done answer is what the owner wants of the connector now. */
const SETTLES: ReadonlySet<unknown> = new Set([
  "connector.stop",
  "connector.start",
  "connector.repair",
  "connector.save-and-connect",
]);

/** The Stop goes on in Go until the client of an earlier run is gone. */
const EARLIER_CLIENT = "CONNECTOR_EARLIER_CLIENT_ENDING";

/** They change no choice of the owner, and Farol also runs them by itself. */
const CHECKS: ReadonlySet<unknown> = new Set([
  "computer.verify-workspace",
  "host.verify-codex",
]);

const UNCONFIRMED = "CONNECTOR_STOP_UNCONFIRMED";
/** Go stopped what ran, over settings that it resumes nothing from. */
const UNKNOWN_SETTINGS = "CONNECTOR_RUNTIME_OUTCOME_UNKNOWN";

type Wish = Readonly<{ kind?: unknown; workspaceId?: unknown }>;

type StopEngine = Readonly<{
  backendAvailable: boolean;
  connection?: Readonly<{
    seen?: Pick<ConnectionSeen, "earlierClient"> | undefined;
  }>;
}>;

export function createConnectorStops(
  changesAuthority: (kind: string) => boolean,
  engine: () => StopEngine | null,
) {
  // Each command that stops the connector, until its answer says it is done.
  const open = new Set<Wish>();
  // Those that an engine goes on with by itself, with that engine.
  const goingOn = new Map<Wish, StopEngine | null>();
  // Each owner's change of the authority that is not known as made or refused.
  const unsure = new Set<Wish>();
  // Those that are still asked, and the commands among them.
  const asked = new Set<Promise<unknown>>();
  const underWay = new Set<Wish>();

  /** What Go shows now: a Stop it went on with is done. */
  function look(): void {
    const core = engine();
    if (core?.connection?.seen?.earlierClient !== "closed") return;
    for (const [wish, of] of goingOn)
      if (of === core) {
        open.delete(wish);
        goingOn.delete(wish);
      }
  }

  function goesOn(wishes: readonly Wish[]): void {
    for (const wish of wishes) goingOn.set(wish, engine());
    // Go may have finished it before its answer was taken here.
    look();
  }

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
    look,
    /**
     * A change of the owner has no answer, so that what it was to take away may
     * still be saved. His next change that is made ends it.
     */
    withholds: (): boolean => unsure.size > 0,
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
      // One that is still asked has its own answer to come.
      const before = [...open].filter((wish) => !underWay.has(wish));
      if (before.length === 0) return;
      for (const earlier of before) goingOn.delete(earlier);
      const { status, code } = await asking(stop());
      if (status === "done" || code === UNKNOWN_SETTINGS)
        for (const earlier of before) open.delete(earlier);
      else if (code === EARLIER_CLIENT) goesOn(before);
    },
    /** For Quit: waits for those still asked, and rejects while one is open. */
    ended: async (): Promise<void> => {
      await Promise.allSettled([...asked]);
      if (open.size > 0) throw new Error(UNCONFIRMED);
    },
    /**
     * What the launch says of the connector besides what the app started with.
     * As the successor of a lost core a start of it counts with the starts that
     * the cores before made. While a Stop is open no look of Go gives it back,
     * now or later.
     */
    launch: (
      succeeds: boolean,
    ): Readonly<{ successor?: true; previousRunClean?: false }> => {
      if (open.size > 0) return { previousRunClean: false };
      return succeeds ? { successor: true } : {};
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
      const unsureBefore = [...unsure];
      const wish = { kind, workspaceId };
      const changes = typeof kind === "string" && changesAuthority(kind);
      if (changes && !CHECKS.has(kind)) unsure.add(wish);
      const core = engine();
      if (stops(kind)) {
        open.add(wish);
        underWay.add(wish);
      }
      let result: ProductConfigurationResult;
      try {
        result = await (open.has(wish) ? asking(run()) : run());
      } finally {
        underWay.delete(wish);
      }
      if (result.ok || mappedOperationOutcome(result.error) !== "unknown")
        unsure.delete(wish);
      if (result.ok && changes && !CHECKS.has(kind))
        for (const earlier of unsureBefore) unsure.delete(earlier);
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
      else if (result.error === EARLIER_CLIENT) goesOn([wish]);
      return result;
    },
  });
}

export type ConnectorStops = ReturnType<typeof createConnectorStops>;
