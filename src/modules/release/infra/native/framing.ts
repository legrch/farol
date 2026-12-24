import { fail, header, type TransportFailure } from "./failure";

export type HttpsResponse = Readonly<{
  statusCode: number;
  headers: Readonly<Record<string, string | readonly string[] | undefined>>;
  body: AsyncIterable<Uint8Array>;
  complete(): boolean;
  destroy(): void;
}>;

export function lengthFailure(
  response: HttpsResponse,
  limit: number,
): TransportFailure | null {
  const encoding = header(response.headers["content-encoding"]);
  if (encoding !== null && encoding.toLowerCase() !== "identity")
    return fail("network_failure", "content_encoding");
  const raw = response.headers["content-length"];
  if (raw === undefined) return null;
  const length = header(raw);
  if (length === null || !/^(0|[1-9][0-9]*)$/u.test(length))
    return fail("network_failure", "content_length");
  return BigInt(length) > BigInt(limit) ? fail("oversize", "limit") : null;
}

// A limit with no end given waits GitHub's own minimum; one that names a far
// time is not waited for beyond an hour, its usual window.
const LIMIT_WAIT_MIN_MS = 60_000;
const LIMIT_WAIT_MAX_MS = 60 * 60_000;

/** What an answer other than 200 says about why, by who gave it. */
export function statusFailure(
  response: HttpsResponse,
  from: "api" | "asset" | "file_host",
): TransportFailure {
  const status = response.statusCode;
  const wait = header(response.headers["retry-after"]);
  const spent = header(response.headers["x-ratelimit-remaining"]) === "0";
  // The file host answers 403 for an expired address, not for a limit.
  if (
    status === 429 ||
    (status === 403 && (from !== "file_host" || wait !== null || spent))
  ) {
    const now = Date.now();
    const reset = header(response.headers["x-ratelimit-reset"]);
    const at =
      wait !== null && /^[0-9]{1,9}$/u.test(wait)
        ? now + Number(wait) * 1000
        : spent && reset !== null && /^[0-9]{1,12}$/u.test(reset)
          ? Number(reset) * 1000
          : now;
    const retryAt =
      at > now
        ? Math.min(at, now + LIMIT_WAIT_MAX_MS)
        : now + LIMIT_WAIT_MIN_MS;
    return fail("rate_limited", "http_status", "known", retryAt);
  }
  return status === 404 && from !== "api"
    ? fail("release_withdrawn", "http_status")
    : fail("network_failure", "http_status");
}
