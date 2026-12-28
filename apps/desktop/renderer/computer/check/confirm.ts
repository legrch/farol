// Reads the saved confirmation of the earlier test. Nothing is sent to ChatGPT.
import type { Intent } from "../../../../../src/ui/renderer/contract";

export type ConfirmPort = Readonly<{
  /** A test under way, and a read already under way, keep this one back. */
  busy: { current: boolean };
  reading: { current: boolean };
  refreshing(value: boolean): void;
  /** What the read told, or nothing while it runs. */
  told(sentence: string | null): void;
  refresh(): Promise<Intent | null>;
}>;

const sentence = (observed: Intent | null): string =>
  observed?.state === "applied"
    ? "Status updated from this Dev’s saved confirmation."
    : observed?.code === "CONNECTOR_ATTACHMENT_NOT_FOUND"
      ? "No confirmation has reached this Dev. The earlier test remains unconfirmed."
      : observed?.state === "unknown"
        ? "The status read could not be confirmed. The saved attempt has been kept; it will not be repeated."
        : "Status refreshed. No new confirmation is available; no message was sent.";

export async function readConfirmation(port: ConfirmPort): Promise<void> {
  if (port.reading.current || port.busy.current) return;
  port.reading.current = true;
  port.refreshing(true);
  port.told(null);
  try {
    port.told(sentence(await port.refresh()));
  } finally {
    port.reading.current = false;
    port.refreshing(false);
  }
}
