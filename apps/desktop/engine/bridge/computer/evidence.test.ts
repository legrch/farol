import { execFileSync } from "node:child_process";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it, vi } from "vitest";
import { BridgeError, RequestNotSentError } from "../errors.ts";
import { ExportUnsentError, exportSupport, writeSupport } from "./evidence.ts";
import type { SupportExportRequest } from "../wire.ts";

const digest = "a".repeat(64);
const body: SupportExportRequest = {
  target: "/fixture/support.json",
  generatedAt: "2026-12-23T11:00:00.000Z",
  build: {
    schema: 1,
    product: "Farol",
    version: "0.2.7",
    bundleId: "io.github.legrch.farol",
    updateChannel: "local-preview-only",
    builtAt: "2026-12-20T09:00:00.000Z",
    sourceCommit: "b".repeat(40),
    sourceTreeDigest: digest,
    sourceDirty: false,
    buildId: digest,
  },
  runtimeState: "ready",
  nativeFilesystem: true,
  nativeAgent: false,
  liveProvider: false,
  node: "24.20.0",
  tasksTotal: 0,
  tasksRunning: 0,
  tasksWaiting: 0,
  tasksFailed: 0,
  writer: "1795514400000-00000000-0000-4000-8000-000000000001",
  unmappedCodes: 0,
  writeFailures: 0,
  droppedEntries: 0,
  unrecordedUncertainEntries: 0,
  rejectedMetadata: 0,
  recentRejections: [],
  activeLifecycles: [],
};
const receipt = { fileName: "support.json", bytes: 7, sha256: digest };
const context = {
  profileId: "a".repeat(64),
  backendGeneration: "generation",
};

type Sent = { id: string; operationId: string };

function client(answer: (sent: Sent) => object) {
  const request = vi.fn(
    async (_method: string, _body: unknown, options: unknown) =>
      answer(options as Sent) as never,
  );
  return { request, verifiedContext: context };
}

const ok = (sent: Sent, change: object = {}) => ({
  requestId: sent.id,
  operationId: sent.operationId,
  context,
  status: "ok",
  data: receipt,
  ...change,
});

describe("support report request", () => {
  it("asks once, as an effect, and answers the receipt", async () => {
    const core = client((sent) => ok(sent));
    await expect(exportSupport(core, body)).resolves.toEqual(receipt);
    expect(core.request).toHaveBeenCalledTimes(1);
    const [method, sent, options] = core.request.mock.calls[0]!;
    expect(method).toBe("computer.support.export");
    expect(sent).toBe(body);
    expect(options).toMatchObject({
      operationId: expect.any(String),
      timeoutMs: 30000,
    });
  });

  it.each([
    [
      "a refusal",
      { status: "refused", code: "SUPPORT_EXPORT_TOO_LARGE", data: undefined },
      "SUPPORT_EXPORT_TOO_LARGE",
    ],
    [
      "an unknown outcome",
      {
        status: "unknown",
        code: "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
        data: undefined,
      },
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    ],
    [
      "another request",
      { requestId: "other" },
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    ],
    [
      "another operation",
      { operationId: "other" },
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    ],
    [
      "another core",
      { context: { ...context, backendGeneration: "later" } },
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    ],
    [
      "a receipt with more than it",
      { data: { ...receipt, target: "/fixture" } },
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    ],
    [
      "a command the core does not serve",
      {
        status: "unavailable",
        code: "capability_unavailable",
        data: undefined,
      },
      "SUPPORT_EXPORT_FAILED",
    ],
  ])("is no receipt after %s", async (_label, change, code) => {
    const core = client((sent) => {
      const outcome: Record<string, unknown> = ok(sent, change);
      if (outcome.data === undefined) delete outcome.data;
      return outcome;
    });
    await expect(exportSupport(core, body)).rejects.toThrow(code);
    expect(core.request).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["timed out", new BridgeError("unknown", "response_timeout")],
    ["lost with the core", new BridgeError("unknown", "backend_unavailable")],
    ["failed in an unforeseen way", new Error("closed")],
  ])("is unknown, and not sent again, once %s", async (_label, error) => {
    const core = client(() => {
      throw error;
    });
    await expect(exportSupport(core, body)).rejects.toThrow(
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    );
    expect(core.request).toHaveBeenCalledTimes(1);
  });

  it.each([
    ["the pipe was full", new RequestNotSentError(), true],
    [
      "the core is gone",
      new BridgeError("unavailable", "backend_unavailable"),
      true,
    ],
    // A refusal may be the core's own answer to a command it received.
    ["it was refused", new BridgeError("refused", "stale_context"), false],
  ])("has failed where %s", async (_label, error, unsent) => {
    const core = client(() => {
      throw error;
    });
    const failure = await exportSupport(core, body).catch((caught) => caught);
    expect(failure.message).toBe("SUPPORT_EXPORT_FAILED");
    expect(failure instanceof ExportUnsentError).toBe(unsent);
  });

  it("sends nothing to a core that never answered its handshake", async () => {
    const core = client((sent) => ok(sent));
    const unready = {
      request: core.request,
      get verifiedContext(): never {
        throw new BridgeError("unavailable", "handshake_required");
      },
    };
    await expect(exportSupport(unready, body)).rejects.toThrow(
      ExportUnsentError,
    );
    expect(core.request).not.toHaveBeenCalled();
  });

  it("sends nothing the wire does not carry", async () => {
    const core = client((sent) => ok(sent));
    await expect(
      exportSupport(core, { ...body, diagnostics: "x" } as never),
    ).rejects.toThrow("SUPPORT_EXPORT_FAILED");
    expect(core.request).not.toHaveBeenCalled();
  });
});

describe("support report without a core", () => {
  const folders: string[] = [];
  afterEach(async () => {
    vi.useRealTimers();
    for (const folder of folders.splice(0))
      await fs.rm(folder, { recursive: true, force: true });
  });
  async function executable(script: string) {
    const folder = await fs.mkdtemp(path.join(os.tmpdir(), "farol-alone-"));
    folders.push(folder);
    const file = path.join(folder, "farol");
    // A shell writes it: Linux refuses to run a file that a process forked
    // meanwhile still holds open for writing.
    execFileSync("/bin/sh", ["-c", 'cat >"$0" && chmod 700 "$0"', file], {
      input: `#!/bin/sh\n${script}\n`,
    });
    return { folder, file };
  }
  const line = (value: object, status: number) =>
    `/bin/cat >/dev/null\necho '${JSON.stringify(value)}'\nexit ${status}`;

  it("runs the one command with the request and no environment", async () => {
    vi.stubEnv("FAROL_ALONE_CANARY", "set");
    const { folder, file } = await executable(
      `[ "$#" = 1 ] && [ "$1" = export-support ] || exit 9
[ -z "$FAROL_ALONE_CANARY" ] && [ -z "$HOME" ] || exit 9
/bin/cat > "\${0%/*}/request"
echo '${JSON.stringify(receipt)}'`,
    );
    await expect(writeSupport(file, body)).resolves.toEqual(receipt);
    const sent = await fs.readFile(path.join(folder, "request"), "utf8");
    expect(JSON.parse(sent)).toEqual(body);
    vi.unstubAllEnvs();
  });

  it.each([
    "SUPPORT_EXPORT_FAILED",
    "SUPPORT_EXPORT_TOO_LARGE",
    "SUPPORT_EXPORT_UNSAFE",
    "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
  ])("keeps the reason %s", async (code) => {
    const { file } = await executable(line({ code }, 1));
    await expect(writeSupport(file, body)).rejects.toThrow(code);
  });

  it.each([
    ["another reason", line({ code: "OTHER" }, 1)],
    ["a receipt from a failed run", line(receipt, 1)],
    ["more than a receipt", line({ ...receipt, target: "/fixture" }, 0)],
    ["no line", "/bin/cat >/dev/null\nexit 2"],
    ["an ended process", "/bin/cat >/dev/null\nkill -KILL $$"],
    ["too much", "/bin/cat >/dev/null\n/bin/cat /dev/zero"],
  ])("is unknown after %s", async (_label, script) => {
    const { file } = await executable(script);
    await expect(writeSupport(file, body)).rejects.toThrow(
      "SUPPORT_EXPORT_OUTCOME_UNKNOWN",
    );
  });

  it("stops a run after 25 seconds and takes it as unknown", async () => {
    const { file } = await executable("exec /bin/sleep 600");
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    let ended: unknown;
    const run = writeSupport(file, body).catch((error) => (ended = error));
    await vi.advanceTimersByTimeAsync(24999);
    expect(ended).toBeUndefined();
    await vi.advanceTimersByTimeAsync(1);
    await run;
    expect((ended as Error).message).toBe("SUPPORT_EXPORT_OUTCOME_UNKNOWN");
  });

  it("has failed where nothing could start", async () => {
    const { folder } = await executable("exit 0");
    await expect(
      writeSupport(path.join(folder, "missing"), body),
    ).rejects.toThrow("SUPPORT_EXPORT_FAILED");
    await expect(
      writeSupport(path.join(folder, "farol"), {
        ...body,
        diagnostics: "x",
      } as never),
    ).rejects.toThrow("SUPPORT_EXPORT_FAILED");
  });
});
