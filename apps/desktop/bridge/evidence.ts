import { randomUUID } from "node:crypto";
import type { Client } from "./client.ts";
import {
  validate,
  type Json,
  type SupportExportRequest,
  type SupportExportResponse,
} from "./wire.ts";

// The longest the pipe allows: a request that times out ends the pipe.
const exportMillis = 30000;
const failed = "SUPPORT_EXPORT_FAILED";

/**
 * Asks Go, once, to build the support report and write it to the chosen file.
 * Anything but the receipt is an error, a refusal's with its code. An answer
 * that is lost, or is not for this request, is no receipt: the file may be
 * there, and the command is not sent again.
 */
export async function exportSupport(
  client: Pick<Client, "request" | "verifiedContext">,
  body: SupportExportRequest,
): Promise<SupportExportResponse> {
  if (!validate("SupportExportRequest", body)) throw new Error(failed);
  const context = { ...client.verifiedContext };
  const id = randomUUID();
  const operationId = randomUUID();
  const outcome = await client.request(
    "computer.support.export",
    body as unknown as Json,
    { id, operationId, timeoutMs: exportMillis },
  );
  if (
    !validate("Outcome", outcome) ||
    outcome.requestId !== id ||
    outcome.operationId !== operationId ||
    outcome.context.profileId !== context.profileId ||
    outcome.context.backendGeneration !== context.backendGeneration
  )
    throw new Error(failed);
  if (outcome.status === "refused") throw new Error(outcome.code ?? failed);
  if (
    outcome.status !== "ok" ||
    !validate("SupportExportResponse", outcome.data)
  )
    throw new Error(failed);
  return outcome.data as unknown as SupportExportResponse;
}
