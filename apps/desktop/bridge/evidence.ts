import { randomUUID } from "node:crypto";
import type { Client } from "./client.ts";
import { notSent } from "./errors.ts";
import {
  validate,
  type Json,
  type SupportExportRequest,
  type SupportExportResponse,
} from "./wire.ts";

// The longest the pipe allows: a request that times out ends the pipe.
const exportMillis = 30000;
const failed = "SUPPORT_EXPORT_FAILED";
const unknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN";

/**
 * Asks Go, once, to build the support report and write it to the chosen file.
 * Anything but the receipt is an error that carries a code. A refusal keeps
 * the core's, and a command that provably ran nothing has failed. A sent one
 * whose answer is lost, is unknown or is not for this request may have left
 * the file there: that is unknown, and the command is not sent again.
 */
export async function exportSupport(
  client: Pick<Client, "request" | "verifiedContext">,
  body: SupportExportRequest,
): Promise<SupportExportResponse> {
  if (!validate("SupportExportRequest", body)) throw new Error(failed);
  const id = randomUUID();
  const operationId = randomUUID();
  let context;
  let outcome;
  try {
    context = { ...client.verifiedContext };
    outcome = await client.request(
      "computer.support.export",
      body as unknown as Json,
      { id, operationId, timeoutMs: exportMillis },
    );
  } catch (error) {
    throw new Error(notSent(error) ? failed : unknown);
  }
  if (
    !validate("Outcome", outcome) ||
    outcome.requestId !== id ||
    outcome.operationId !== operationId ||
    outcome.context.profileId !== context.profileId ||
    outcome.context.backendGeneration !== context.backendGeneration
  )
    throw new Error(unknown);
  if (outcome.status === "refused") throw new Error(outcome.code ?? failed);
  // The core serves no such command.
  if (outcome.status === "unavailable" || outcome.status === "unsupported")
    throw new Error(failed);
  if (
    outcome.status !== "ok" ||
    !validate("SupportExportResponse", outcome.data)
  )
    throw new Error(unknown);
  return outcome.data as unknown as SupportExportResponse;
}
