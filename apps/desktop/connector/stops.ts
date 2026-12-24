import type { ProductConfigurationResult } from "../../../src/pkg/product-settings/contract";
import { mappedOperationOutcome } from "../renderer/operation-outcomes";

// Whether the owner still waits for the connector to stop. A Go core started in
// place of a lost one reads only what the lost one recorded, so a Stop, or a
// change that stops the connector, that never got its answer is known here
// alone, and the connection is not given back over it.

/** Their done answer is what the owner wants of the connector now. */
const SETTLES: ReadonlySet<unknown> = new Set([
  "connector.stop",
  "connector.start",
  "connector.repair",
  "connector.save-and-connect",
]);

export function createConnectorStops(
  changesAuthority: (kind: string) => boolean,
) {
  // Each command that stops the connector, until its answer says it is done.
  const open = new Set<object>();

  const stops = (kind: unknown): boolean =>
    kind === "connector.stop" ||
    kind === "connector.configure" ||
    kind === "connector.save-and-connect" ||
    (typeof kind === "string" && changesAuthority(kind));

  return Object.freeze({
    /** No command that stops the connector is without a done answer. */
    answered: () => open.size === 0,
    /**
     * What the launch says of a core in place of a lost one: it takes over the
     * connector where that ran under the lost one and nothing stopped it.
     */
    launch: (ran: boolean): Readonly<{ successor?: true }> =>
      ran && open.size === 0 ? { successor: true } : {},
    /** Every product command passes here with its answer. */
    around: async (
      value: unknown,
      run: () => Promise<ProductConfigurationResult>,
    ): Promise<ProductConfigurationResult> => {
      const kind = (value as Readonly<{ kind?: unknown }> | null)?.kind;
      const before = [...open];
      const wish = {};
      if (stops(kind)) open.add(wish);
      const result = await run();
      if (result.ok) {
        open.delete(wish);
        if (SETTLES.has(kind))
          for (const earlier of before) open.delete(earlier);
      }
      // A refused change was not made. A Stop that was not done is still wanted,
      // also one refused because the engine was not there.
      else if (
        kind !== "connector.stop" &&
        mappedOperationOutcome(result.error) !== "unknown"
      )
        open.delete(wish);
      return result;
    },
  });
}

export type ConnectorStops = ReturnType<typeof createConnectorStops>;
