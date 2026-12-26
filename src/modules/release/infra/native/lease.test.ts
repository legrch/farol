import { afterEach, beforeEach, describe, expect, it } from "vitest";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import {
  createLeaseWriter,
  LEASE_FILE,
  localStartParser,
  readProcessIdentity,
  type ExtractionLease,
  type ProcessRead,
} from "./lease";

const START = "Thu Nov 26 10:00:00 2026";
const LATER = "Thu Nov 26 10:00:05 2026";
const answering =
  (text: string): ProcessRead =>
  async () => ({ stdout: `${text}\n`, stderr: "" });
const absent: ProcessRead = async () => {
  throw Object.assign(new Error("exit 1"), {
    code: 1,
    stdout: "",
    stderr: "",
  });
};

describe("process identity", () => {
  it("reads the start text and its instant", async () => {
    expect(await readProcessIdentity(4000, answering(START))).toEqual({
      processStart: START,
      startedAtMs: Date.parse(START),
    });
  });
  it("reports a clean ps absence as no process", async () => {
    expect(await readProcessIdentity(4000, absent)).toBeNull();
  });
  it.each([
    ["a failed probe", async () => Promise.reject(new Error("timeout"))],
    [
      "a non-clean exit",
      async () =>
        Promise.reject(
          Object.assign(new Error("exit 1"), {
            code: 1,
            stdout: "",
            stderr: "denied",
          }),
        ),
    ],
    ["stderr output", async () => ({ stdout: `${START}\n`, stderr: "warn" })],
    ["unparsable text", async () => ({ stdout: "yesterday\n", stderr: "" })],
    ["an empty answer", async () => ({ stdout: "\n", stderr: "" })],
  ] as const)("does not report %s as absence", async (_name, read) => {
    await expect(readProcessIdentity(4000, read)).rejects.toThrow();
  });
});

describe("lease writer", () => {
  let directory: string;
  beforeEach(async () => {
    directory = await fs.mkdtemp(path.join(os.tmpdir(), "farol-lease-"));
  });
  afterEach(async () => {
    await fs.rm(directory, { recursive: true, force: true });
  });
  const writer = () =>
    createLeaseWriter({
      directory,
      ownerPid: 4000,
      owner: { processStart: START, startedAtMs: Date.parse(START) },
      handle: "handle",
      zone: null,
      now: () => 1_000,
    });
  const read = async () =>
    JSON.parse(
      await fs.readFile(path.join(directory, LEASE_FILE), "utf8"),
    ) as ExtractionLease;
  it("writes a private lease", async () => {
    await writer().create();
    const stat = await fs.lstat(path.join(directory, LEASE_FILE));
    expect(stat.mode & 0o777).toBe(0o600);
    expect(await read()).toMatchObject({
      ownerPid: 4000,
      phase: "created",
      createdAt: 1_000,
      updatedAt: 1_000,
      children: [],
    });
  });
  it("announces a spawn, then records the child, leaving no temporary file", async () => {
    const lease = writer();
    await lease.create();
    await lease.beginSpawn();
    expect((await read()).phase).toBe("spawning");
    await lease.childSpawned(4100);
    expect(await read()).toMatchObject({
      phase: "spawned",
      children: [{ pid: 4100, processStart: null, startedAtMs: null }],
    });
    await lease.childIdentified(4100, {
      processStart: LATER,
      startedAtMs: Date.parse(LATER),
    });
    expect(await read()).toMatchObject({
      phase: "spawned",
      children: [{ pid: 4100, processStart: LATER }],
    });
    expect(await fs.readdir(directory)).toEqual([LEASE_FILE]);
  });
  it("keeps the previous lease whole when a revision cannot be published", async () => {
    const lease = writer();
    await lease.create();
    await fs.mkdir(path.join(directory, `${LEASE_FILE}.1.tmp`));
    await expect(lease.beginSpawn()).rejects.toThrow();
    expect((await read()).phase).toBe("created");
  });
  it("serialises concurrent revisions in call order", async () => {
    const lease = writer();
    await lease.create();
    await Promise.all([lease.beginSpawn(), lease.childSpawned(4100)]);
    expect(await read()).toMatchObject({
      phase: "spawned",
      children: [{ pid: 4100, processStart: null }],
    });
  });
  it("lists a second child beside the first and identifies only its own pid", async () => {
    const lease = writer();
    await lease.create();
    await lease.childSpawned(4100);
    await lease.childSpawned(4200);
    await lease.childIdentified(4200, {
      processStart: LATER,
      startedAtMs: Date.parse(LATER),
    });
    expect((await read()).children).toEqual([
      { pid: 4100, processStart: null, startedAtMs: null },
      { pid: 4200, processStart: LATER, startedAtMs: Date.parse(LATER) },
    ]);
  });
});

describe("one wall-clock start, one instant", () => {
  // US Eastern, 2026: clocks fall back at 06:00Z on 1 Nov and spring forward at
  // 07:00Z on 8 Mar. The offset is UTC minus local, in minutes.
  const eastern = (ms: number) =>
    ms >= Date.UTC(2026, 10, 1, 6) || ms < Date.UTC(2026, 2, 8, 7) ? 300 : 240;
  const parse = localStartParser(eastern);
  it("converts an unambiguous local time", () => {
    expect(parse("Thu Nov 26 10:00:00 2026")).toBe(
      Date.UTC(2026, 10, 26, 15, 0, 0),
    );
    expect(parse("Sat Jul  4 10:00:00 2026")).toBe(
      Date.UTC(2026, 6, 4, 14, 0, 0),
    );
  });
  it("refuses the repeated hour, which names two instants", () => {
    expect(parse("Sun Nov  1 01:30:00 2026")).toBeNaN();
  });
  it("refuses the skipped hour, which names none", () => {
    expect(parse("Sun Mar  8 02:30:00 2026")).toBeNaN();
  });
  it("refuses text that is not a start", () => {
    expect(parse("yesterday")).toBeNaN();
    expect(parse("Thu Foo 26 10:00:00 2026")).toBeNaN();
  });
  it("records no instant for an ambiguous start", async () => {
    const ambiguous = "Sun Nov  1 01:30:00 2026";
    expect(
      await readProcessIdentity(4000, answering(ambiguous), parse),
    ).toEqual({ processStart: ambiguous, startedAtMs: null });
  });
});
