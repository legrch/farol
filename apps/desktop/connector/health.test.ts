import { writeFileSync } from "node:fs";
import { afterEach, expect, it, vi } from "vitest";
import fixture from "../../../tests/fixtures/tunnel-health.json" with { type: "json" };
import { connectorHealthWire, readConnectorHealth } from "./health";
import { parseConnectorHealthSnapshot } from "../bridge/health";
import { validate } from "../bridge/wire";

// Producer-shaped passive HTTP fixtures only: no real helper/upstream/account.
const report = () => ({
  schema_version: 1,
  live: true,
  ready: true,
  snapshot_at: "2026-10-18T12:00:00Z",
  runtime: {
    instance_id: "instance-A",
    started_at: "2026-10-18T11:00:00Z",
    lifecycle: "running",
  },
  components: {
    "control-plane": {
      status: "unknown",
      state: "polling",
      observed_at: "2026-10-18T11:59:00Z",
      limited: false,
      details: {
        last_attempt: "2026-10-18T11:59:00Z",
        consecutive_failures: 0,
        current_poll_age_seconds: 60,
        configured_wait_seconds: 120,
        effective_wait_seconds: 120,
        deadline_seconds: 180,
      },
    },
  },
});
afterEach(() => vi.unstubAllGlobals());

it("reads the exact bounded health endpoint once, retaining only normalized facts", async () => {
  const body = report();
  Object.assign(body, { private_extra: "DO_NOT_RETAIN" });
  const fetch = vi.fn<typeof globalThis.fetch>(async () => Response.json(body));
  vi.stubGlobal("fetch", fetch);
  const value = await readConnectorHealth("http://127.0.0.1:43125");
  expect(value?.controlPlane?.status).toBe("unknown");
  expect(value?.controlPlane?.details?.currentPollAgeSeconds).toBe(60);
  expect(JSON.stringify(value)).not.toContain("DO_NOT_RETAIN");
  expect(fetch).toHaveBeenCalledTimes(1);
  expect(fetch.mock.calls[0]![0].toString()).toBe(
    "http://127.0.0.1:43125/health?details=true",
  );
  expect(fetch.mock.calls[0]![1]).toMatchObject({
    redirect: "error",
    signal: expect.any(AbortSignal),
  });
});

it.each([
  "https://127.0.0.1:123",
  "http://example.com:123",
  "http://localhost:123",
  "http://user:password@127.0.0.1:123",
  "http://127.0.0.1:123/private",
  "http://127.0.0.1:123?key=private",
])("refuses a foreign locator before fetch: %s", async (base) => {
  const fetch = vi.fn<typeof globalThis.fetch>();
  vi.stubGlobal("fetch", fetch);
  expect(await readConnectorHealth(base)).toBeNull();
  expect(fetch).not.toHaveBeenCalled();
});

it.each([404, 401, 503, 504])(
  "withholds HTTP %s without retry or raw body",
  async (status) => {
    const cancel = vi.fn();
    const body = new ReadableStream({ cancel });
    const fetch = vi.fn<typeof globalThis.fetch>(
      async () => new Response(body, { status }),
    );
    vi.stubGlobal("fetch", fetch);
    expect(await readConnectorHealth("http://127.0.0.1:123")).toBeNull();
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(cancel).toHaveBeenCalledTimes(1);
  },
);

it.each([
  "not-json",
  "{",
  JSON.stringify({ ...report(), schema_version: 99 }),
  "x".repeat(65537),
])("withholds malformed, unsupported or oversized aggregate", async (body) => {
  const fetch = vi.fn<typeof globalThis.fetch>(async () => new Response(body));
  vi.stubGlobal("fetch", fetch);
  expect(await readConnectorHealth("http://127.0.0.1:123")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(1);
});

it("bounds decoded bytes, rejects malformed UTF-8 and observes network failure without retry", async () => {
  const fetch = vi.fn<typeof globalThis.fetch>(
    async () => new Response(new Uint8Array([0xff])),
  );
  vi.stubGlobal("fetch", fetch);
  expect(await readConnectorHealth("http://127.0.0.1:123")).toBeNull();
  fetch.mockRejectedValueOnce(new Error("private-error"));
  expect(await readConnectorHealth("http://127.0.0.1:123")).toBeNull();
  expect(fetch).toHaveBeenCalledTimes(2);
});

it("maps only the fixed wire fields, preserving zeroes, sparse optionals and fractional seconds", () => {
  const raw = report();
  raw.components["control-plane"].details.current_poll_age_seconds =
    0.000000001;
  const parsed = parseConnectorHealthSnapshot(raw)!;
  const wire = connectorHealthWire(parsed)!;
  expect(validate("ComputerConnectorHealthSnapshot", wire)).toBe(true);
  expect(wire.controlPlane?.details).toMatchObject({
    consecutiveFailures: "0",
    currentPollAgeSeconds: "0.000000001",
    configuredWaitSeconds: "120",
  });
  expect(wire.controlPlane?.details).not.toHaveProperty("lastSuccessMillis");
  expect(wire).not.toHaveProperty("responseDelivery");
  expect(Object.isFrozen(wire.controlPlane?.details)).toBe(true);
  expect(wire.controlPlane?.details).not.toHaveProperty("last_attempt");
});

// The rows modules/computer/infra/tunnel replays: the exact response bytes and
// the wire snapshot the current read and mapping make of them, or null.
// Regenerate the file with FAROL_WRITE_FIXTURES=1, never by hand.
it("matches the shared health rows", async () => {
  const full = () => ({
    schema_version: 1,
    live: true,
    ready: true,
    truncated: false,
    snapshot_at: "2026-10-18T12:00:00.123456789Z",
    runtime: {
      instance_id: "instance-A_1",
      started_at: "2026-10-18t11:00:00+00:00",
      lifecycle: "running",
      limited: false,
    },
    components: {
      "control-plane": {
        status: "ok",
        state: "polling",
        limited: false,
        observed_at: "2026-10-18T11:59:00z",
        details: {
          last_attempt: "2026-10-18T11:59:00Z",
          last_success: "2026-10-18T11:58:00.5Z",
          last_error: "2026-10-18T11:57:00Z",
          next_retry: "2026-10-18T12:01:00Z",
          consecutive_failures: 2,
          current_poll_age_seconds: 60.5,
          configured_wait_seconds: 120,
          effective_wait_seconds: 0,
          deadline_seconds: 180,
          failure_category: "http_error",
          http_status: 503,
        },
      },
      "response-delivery": {
        status: "degraded",
        state: "delivering_1",
        limited: true,
        observed_at: null,
        details: {
          in_progress: 0,
          attempts: 1,
          retries: 2,
          accepted: 3,
          completed: 4,
          terminal_failures: 5,
          last_accepted: "2026-10-18T11:59:01Z",
          last_completed: "2026-10-18T11:59:02Z",
          last_failure: null,
          disposition: "accepted",
          failure_category: null,
          http_status: 0,
        },
      },
    },
  });
  const rows: { name: string; body: string }[] = [
    { name: "full", body: JSON.stringify(full()) },
  ];
  // One change to the report: `undefined` removes the field. A row carries
  // only the component it is about.
  const change = (path: string, value: unknown) => {
    const report: Record<string, unknown> = full();
    const keys = path.split(".");
    const components = report.components as Record<string, unknown>;
    for (const name of Object.keys(components))
      if (name !== keys[1]) delete components[name];
    let owner = report;
    for (const key of keys.slice(0, -1))
      owner = owner[key] as Record<string, unknown>;
    owner[keys.at(-1)!] = value;
    rows.push({
      name: `${path}=${value === undefined ? "absent" : JSON.stringify(value)}`,
      body: JSON.stringify(report),
    });
  };
  const each = (path: string, values: unknown[]) =>
    values.forEach((value) => change(path, value));
  const bad = [undefined, null, "1"];
  each("schema_version", [...bad, 2, 1.5]);
  each("live", [...bad, false]);
  each("ready", [...bad, false]);
  each("truncated", [...bad, true]);
  each("snapshot_at", [
    ...bad,
    "2026-10-18T12:00:00Z",
    "2026-10-18T12:00:00+01:00",
    "2026-10-18T12:00:00",
    "2026-10-18 12:00:00Z",
    "2026-10-18T12:00:00.Z",
    "2026-10-18T12:00:00.1234567890Z",
    "2026-10-18T12:00:00Z ",
    "2026-02-28T23:59:59Z",
    "2024-02-29T00:00:00Z",
    "2026-02-29T00:00:00Z",
    "2026-13-01T00:00:00Z",
    "2026-00-01T00:00:00Z",
    "2026-01-00T00:00:00Z",
    "2026-10-18T24:00:00Z",
    "2026-10-18T12:60:00Z",
    "2026-10-18T12:00:60Z",
    "1970-01-01T00:00:00Z",
    "1970-01-01T00:00:00.001Z",
    "1969-12-31T23:59:59Z",
    "0070-01-01T00:00:00Z",
    "9999-12-31T23:59:59.999Z",
  ]);
  each("runtime", [undefined, null, [], "x"]);
  each("runtime.instance_id", [
    ...bad.slice(0, 2),
    "",
    "a b",
    "a.b",
    "x".repeat(128),
    "x".repeat(129),
    7,
  ]);
  each("runtime.started_at", [undefined, "never"]);
  each("runtime.lifecycle", [...bad, "starting", "draining", "stopped"]);
  each("runtime.limited", [...bad, true]);
  each("components", [undefined, null, [], {}, "x"]);
  for (const component of ["control-plane", "response-delivery"]) {
    const at = `components.${component}`;
    each(at, [undefined, null, []]);
    each(`${at}.status`, [...bad, "unknown", "disabled", "fine"]);
    each(`${at}.state`, [...bad, "idle", "backoff", "a b", "x".repeat(33)]);
    each(`${at}.limited`, [...bad, true]);
    each(`${at}.observed_at`, [undefined, null, "soon"]);
    each(`${at}.details`, [undefined, null, [], {}, "x"]);
    each(`${at}.details.failure_category`, [
      undefined,
      null,
      "timeout",
      "canceled",
      "network_error",
      "request_error",
      "other",
      "",
      7,
    ]);
    each(`${at}.details.http_status`, [
      undefined,
      null,
      0,
      99,
      100,
      599,
      600,
      200.5,
      "200",
    ]);
  }
  const poll = "components.control-plane.details";
  for (const field of [
    "last_attempt",
    "last_success",
    "last_error",
    "next_retry",
  ])
    each(`${poll}.${field}`, [undefined, null, "soon", 7]);
  each(`${poll}.consecutive_failures`, [
    ...bad,
    0,
    -1,
    1.5,
    Number.MAX_SAFE_INTEGER,
    Number.MAX_SAFE_INTEGER + 1,
  ]);
  for (const field of [
    "current_poll_age_seconds",
    "configured_wait_seconds",
    "effective_wait_seconds",
    "deadline_seconds",
  ])
    each(`${poll}.${field}`, [...bad, -1]);
  // Nine decimals survive; halves round upwards.
  each(
    `${poll}.deadline_seconds`,
    [
      1e-10, 5e-10, 1e-9, 0.0009765625, 1.0029296875, 0.1, 123.4567891234,
      9007199254740.99, 9007199254741,
    ],
  );
  const delivery = "components.response-delivery.details";
  for (const field of [
    "in_progress",
    "attempts",
    "retries",
    "accepted",
    "completed",
    "terminal_failures",
  ])
    each(`${delivery}.${field}`, [undefined, -1]);
  for (const field of ["last_accepted", "last_completed", "last_failure"])
    each(`${delivery}.${field}`, [undefined, "soon"]);
  each(`${delivery}.disposition`, [
    ...bad.slice(0, 2),
    "",
    "a b",
    "x".repeat(32),
    "x".repeat(33),
  ]);
  const text = JSON.stringify(full());
  for (const [name, body] of [
    ["byte order mark", `\ufeff${text}`],
    ["spaces around", ` \n\t${text}\r\n`],
    ["duplicate field, last wins", `{"schema_version":2,${text.slice(1)}`],
    ["duplicate field, last loses", `${text.slice(0, -1)},"live":null}`],
    ["extra fields", `{"__proto__":{"live":1},"private":1,${text.slice(1)}`],
    [
      "number spellings",
      text.replace('"schema_version":1', '"schema_version":1.0e0'),
    ],
    [
      "negative zero",
      text.replace('"consecutive_failures":2', '"consecutive_failures":-0'),
    ],
    [
      "overflowing seconds",
      text.replace('"deadline_seconds":180', '"deadline_seconds":1e400'),
    ],
    ["overflowing counter", text.replace('"attempts":1', '"attempts":1e400')],
    ["trailing value", `${text}{}`],
    ["trailing comma", `${text},`],
    ["truncated text", text.slice(0, -1)],
    ["null", "null"],
    ["array", "[]"],
    ["number", "1"],
    ["string", '"report"'],
    ["empty", ""],
    ["not json", "not-json"],
  ] as const)
    rows.push({ name, body });

  const answered = [];
  for (const row of rows) {
    vi.stubGlobal("fetch", async () => new Response(row.body));
    const sample = await readConnectorHealth("http://127.0.0.1:43125");
    answered.push({
      ...row,
      snapshot: sample === null ? null : connectorHealthWire(sample),
    });
  }
  if (process.env.FAROL_WRITE_FIXTURES === "1")
    writeFileSync(
      "tests/fixtures/tunnel-health.json",
      `[\n${answered.map((row) => JSON.stringify(row)).join(",\n")}\n]\n`,
    );
  else expect(answered).toEqual(fixture);
});
