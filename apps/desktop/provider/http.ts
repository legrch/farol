import type { IncomingMessage, ServerResponse } from "node:http";
import { once } from "node:events";
import { timingSafeEqual } from "node:crypto";
import { UPLOAD_BYTES } from "../bridge/session";

// The provider's HTTP plumbing: bearer check, JSON and refusal replies, the
// bounded request-body read and the server-sent-event stream writes. None of
// it knows what a turn is.

// Codex sends its whole history with every request. This bounds the transport
// only: the upload bound, with a megabyte more for the instructions and the
// tool catalogue beside it. How much of a history a compaction keeps is bounded
// separately and is smaller.
export const MAX_REQUEST_BYTES = UPLOAD_BYTES + 1_024 * 1_024;
// A compaction carries the history that no longer fits a turn, so it gets more.
// Read, parsed and copied it takes several times its size in memory, about
// 150 MB at this bound, so only one that large is read at a time.
export const MAX_COMPACTION_BYTES = 16 * 1_024 * 1_024;
// How much of a larger one is read and dropped, so that its sender is still
// there to take the answer; past this the connection is cut.
const MAX_DRAINED_BYTES = 2 * MAX_COMPACTION_BYTES;

export function authorized(request: IncomingMessage, token: string): boolean {
  const expected = Buffer.from(`Bearer ${token}`, "utf8");
  const supplied = Buffer.from(request.headers.authorization ?? "", "utf8");
  return (
    expected.length === supplied.length && timingSafeEqual(expected, supplied)
  );
}

export function json(
  response: ServerResponse,
  status: number,
  body: Readonly<Record<string, unknown>>,
): void {
  const encoded = JSON.stringify(body);
  response.writeHead(status, {
    "cache-control": "no-store",
    "content-length": Buffer.byteLength(encoded),
    "content-type": "application/json; charset=utf-8",
  });
  response.end(encoded);
}

export function refusal(
  response: ServerResponse,
  status: number,
  code: string,
  message?: string,
): void {
  // A closing provider may have answered this request already.
  if (response.writableEnded) return;
  json(response, status, {
    error: { code, ...(message === undefined ? {} : { message }) },
  });
}

// `enlarge` is asked once, when a body passes the ordinary bound and the
// request may have a larger one; false refuses it as busy.
export async function readBody(
  request: IncomingMessage,
  maximum = MAX_REQUEST_BYTES,
  enlarge: () => boolean = () => true,
): Promise<unknown> {
  let size = 0;
  let limit = MAX_REQUEST_BYTES;
  let busy = false;
  const chunks: Buffer[] = [];
  for await (const chunk of request) {
    const bytes = Buffer.isBuffer(chunk) ? chunk : Buffer.from(chunk);
    size += bytes.length;
    if (size > MAX_DRAINED_BYTES) break;
    // Leaving the loop early destroys the request and its connection.
    if (size > limit && limit < maximum && !busy) {
      if (enlarge()) limit = maximum;
      else busy = true;
    }
    if (size > limit) chunks.length = 0;
    else chunks.push(bytes);
  }
  if (busy) throw new Error("FAROL_COMPACTION_BUSY");
  if (size > limit) throw new Error("FAROL_REQUEST_TOO_LARGE");
  try {
    return JSON.parse(Buffer.concat(chunks).toString("utf8")) as unknown;
  } catch {
    throw new Error("FAROL_REQUEST_INVALID");
  }
}

export async function writeChunk(
  response: ServerResponse,
  value: string,
): Promise<void> {
  if (response.destroyed || response.writableEnded) {
    throw new Error("FAROL_HOST_DELIVERY_LOST");
  }
  if (response.write(value)) return;
  await Promise.race([
    once(response, "drain"),
    once(response, "close").then(() => {
      throw new Error("FAROL_HOST_DELIVERY_LOST");
    }),
  ]);
}

export async function writeEvent(
  response: ServerResponse,
  event: string,
  body: Readonly<Record<string, unknown>>,
): Promise<void> {
  await writeChunk(
    response,
    `event: ${event}\ndata: ${JSON.stringify(body)}\n\n`,
  );
}

export function startStream(response: ServerResponse): void {
  response.writeHead(200, {
    "cache-control": "no-store",
    connection: "keep-alive",
    "content-type": "text/event-stream; charset=utf-8",
    "x-accel-buffering": "no",
  });
  response.flushHeaders();
}
