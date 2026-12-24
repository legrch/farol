import type { ProductSettings } from "../../../src/pkg/product-settings/contract";
import { connectorWorkspaceSelection } from "../../../src/pkg/product-settings/choice";

// A successful check consumes its one-time challenge. Subsequent read-only
// checks use the already validated attachment, scoped to the live runtime and
// Computer authority, rather than asking for a challenge that no longer exists.
export function currentConnectorAttachment(
  settings: ProductSettings,
  expectedBuildId: string,
  expectedWorkspaceId?: string | null,
): NonNullable<
  ProductSettings["connectors"]["secureMcp"]["attachment"]
> | null {
  const connector = settings.connectors.secureMcp;
  const runtime = connector.runtime;
  const attachment = connector.attachment;
  const verified = settings.setup.connect.verified;
  return attachment !== null &&
    connector.challenge === null &&
    runtime?.state === "ready" &&
    connector.tunnelId === attachment.tunnelId &&
    connector.generation === attachment.connectorGeneration &&
    runtime.runtimeGeneration === attachment.runtimeGeneration &&
    runtime.computerGeneration === attachment.computerGeneration &&
    runtime.buildId === attachment.buildId &&
    runtime.buildId === expectedBuildId &&
    settings.computer.generation === attachment.computerGeneration &&
    connectorWorkspaceSelection(settings) === attachment.workspaceId &&
    verified?.workspaceId === attachment.workspaceId &&
    verified.runtimeGeneration === attachment.runtimeGeneration &&
    !settings.setup.connect.outcomeUnknown &&
    (expectedWorkspaceId === undefined ||
      expectedWorkspaceId === attachment.workspaceId)
    ? attachment
    : null;
}

/** Waits for a matching receipt through read-only probes after one send. */
export async function readPendingConnectorReceipt<T>(
  readReceipt: () => Promise<T | null>,
): Promise<T | null> {
  try {
    return await readReceipt();
  } catch (error) {
    // The recorder creates the private file before writing its JSON. An
    // incomplete observation can settle on the next read; a persistently
    // invalid receipt still times out without another ChatGPT message.
    if (
      error instanceof Error &&
      error.message === "CONNECTOR_VERIFICATION_RECEIPT_INVALID"
    ) {
      return null;
    }
    throw error;
  }
}

export async function waitForConnectorAppReceipt<T>(
  readReceipt: () => Promise<T | null>,
  matchesAttempt: (receipt: T) => boolean,
  options: Readonly<{
    timeoutMs?: number;
    intervalMs?: number;
    now?: () => number;
    pause?: (ms: number) => Promise<void>;
  }> = {},
): Promise<T | null> {
  const now = options.now ?? Date.now;
  const pause =
    options.pause ??
    ((ms: number) => new Promise<void>((resolve) => setTimeout(resolve, ms)));
  const deadline = now() + (options.timeoutMs ?? 45_000);
  const interval = options.intervalMs ?? 1_000;
  let stalled = false;
  // One read, waited for no longer than the bound, and its matching answer.
  const read = async (bound: number): Promise<T | null> => {
    let timeout: ReturnType<typeof setTimeout> | undefined;
    const receipt = await Promise.race([
      readReceipt(),
      new Promise<null>((resolve) => {
        timeout = setTimeout(() => {
          stalled = true;
          resolve(null);
        }, bound);
      }),
    ]).finally(() => {
      if (timeout !== undefined) clearTimeout(timeout);
    });
    return receipt !== null && matchesAttempt(receipt) ? receipt : null;
  };
  while (now() < deadline) {
    const receipt = await read(deadline - now());
    if (receipt !== null) return receipt;
    const remaining = deadline - now();
    // A read that stalled had all of the window, though its timer may end just
    // before the clock does. One that slept far past it gets the same last look.
    if (stalled || remaining <= 0)
      return remaining < -interval ? read(interval) : null;
    await pause(Math.min(interval, remaining));
    // A sleep or a stall can carry one pause past the whole window: what
    // arrived meanwhile is still looked for once.
    if (now() > deadline) return read(interval);
  }
  return null;
}
