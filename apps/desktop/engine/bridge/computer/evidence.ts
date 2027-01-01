import { spawn } from "node:child_process";
import { randomUUID } from "node:crypto";
import type { Client } from "../client.ts";
import { BridgeError, RequestNotSentError, notSent } from "../errors.ts";
import {
  validate,
  type Json,
  type SupportExportRequest,
  type SupportExportResponse,
} from "../wire.ts";

// The longest the pipe allows: a request that times out ends the pipe.
const exportMillis = 30000;
const failed = "SUPPORT_EXPORT_FAILED";
const unknown = "SUPPORT_EXPORT_OUTCOME_UNKNOWN";

/** The command never left the desktop: it ran nothing and never will. */
export class ExportUnsentError extends Error {
  constructor() {
    super(failed);
  }
}
const unsent = (error: unknown): boolean =>
  error instanceof RequestNotSentError ||
  (error instanceof BridgeError &&
    (error.state === "unavailable" || error.code === "handshake_required"));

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
    if (unsent(error)) throw new ExportUnsentError();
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

// Go gives up on its folder after 20 seconds and then answers by itself. The
// run is stopped later than that: a kill at the same moment would turn its
// clear answer into an unknown one.
const aloneMillis = 25000;
const answerBytes = 8192;
const reasons = new Set([
  failed,
  unknown,
  "SUPPORT_EXPORT_TOO_LARGE",
  "SUPPORT_EXPORT_UNSAFE",
]);

/**
 * Runs the verified bundled executable once, where no core can take the
 * command: it reads the same request and writes the same report, with no
 * environment. Its one line is a receipt, or the code of why there is none. A
 * run that ends otherwise, or not in time, is unknown.
 */
export function writeSupport(
  executable: string,
  body: SupportExportRequest,
): Promise<SupportExportResponse> {
  return new Promise((resolve, reject) => {
    if (!validate("SupportExportRequest", body)) throw new Error(failed);
    const child = spawn(executable, ["export-support"], {
      env: {},
      stdio: ["pipe", "pipe", "ignore"],
    });
    let answer = Buffer.alloc(0);
    let given = false;
    const give = (result: SupportExportResponse | Error): void => {
      if (given) return;
      given = true;
      clearTimeout(deadline);
      if (result instanceof Error) reject(result);
      else resolve(result);
    };
    // The end of a process held by its folder is not waited for.
    const stop = (): void => {
      child.kill("SIGKILL");
      child.stdout.destroy();
      child.unref();
      give(new Error(unknown));
    };
    const deadline = setTimeout(stop, aloneMillis);
    // Without a process ID nothing started.
    child.on("error", () =>
      give(new Error(child.pid === undefined ? failed : unknown)),
    );
    child.stdout.on("data", (data: Buffer) => {
      if (answer.length + data.length > answerBytes) stop();
      else answer = Buffer.concat([answer, data]);
    });
    child.on("close", (status) => give(answered(status, answer)));
    // A broken input pipe is told by how the process ends.
    child.stdin.on("error", () => {});
    child.stdin.end(JSON.stringify(body));
  });
}

function answered(
  status: number | null,
  answer: Buffer,
): SupportExportResponse | Error {
  try {
    const value: unknown = JSON.parse(answer.toString("utf8"));
    if (status === 0 && validate("SupportExportResponse", value))
      return value as unknown as SupportExportResponse;
    const { code } = value as { code?: unknown };
    if (status === 1 && typeof code === "string" && reasons.has(code))
      return new Error(code);
  } catch {
    // Not a line of this command.
  }
  return new Error(unknown);
}
