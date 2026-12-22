import { createHash } from "node:crypto";
import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import records from "../../../tests/fixtures/provider-turn-records.json" with { type: "json" };
import { startCodexChatGptProvider } from "./chatgpt";
import { turnKey, turnTag } from "./identity";
import { PrivateProviderTurnJournal } from "./journal";
import { canonicalJson } from "./registry";
import { localOwner } from "./local";
import { RouteBAdmission } from "./threads";

const INTENT = "a".repeat(64);
const OTHER_INTENT = "b".repeat(64);
let root = "";

function recordFile(key: string): string {
  return path.join(
    root,
    "turns",
    `${createHash("sha256").update(key).digest("hex")}.json`,
  );
}

beforeEach(async () => {
  root = await fs.realpath(
    await fs.mkdtemp(path.join(os.tmpdir(), "farol-turn-journal-")),
  );
});

afterEach(async () => {
  if (root) await fs.rm(root, { recursive: true, force: true });
});

describe("EV-05 durable provider turn journal", () => {
  it("admits once, then reports a replay or a conflicting intent", async () => {
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
    });

    await expect(journal.admit("turn-a", INTENT)).resolves.toBe("admitted");
    await expect(journal.admit("turn-a", INTENT)).resolves.toBe("replayed");
    await expect(journal.admit("turn-a", OTHER_INTENT)).resolves.toBe(
      "conflict",
    );
    await expect(journal.admit("turn-b", INTENT)).resolves.toBe("admitted");
    expect((await fs.stat(path.join(root, "turns"))).mode & 0o777).toBe(0o700);
    expect((await fs.stat(recordFile("turn-a"))).mode & 0o777).toBe(0o600);
  });

  it("forgets a released request so its repeat is admitted again", async () => {
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
    });

    await expect(journal.admit("turn-a", INTENT)).resolves.toBe("admitted");
    await journal.release("turn-a");
    await expect(fs.stat(recordFile("turn-a"))).rejects.toMatchObject({
      code: "ENOENT",
    });
    await expect(journal.admit("turn-a", INTENT)).resolves.toBe("admitted");
    // Releasing what was never admitted, or twice, changes nothing.
    await journal.release("turn-unknown");
    await expect(journal.admit("turn-a", INTENT)).resolves.toBe("replayed");
  });

  it("treats a record left unreadable by a crash as unknown, never as new", async () => {
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
    });
    await journal.admit("turn-seed", INTENT);
    // A crash between exclusive creation and the durable write.
    await fs.writeFile(recordFile("turn-crashed"), "", { mode: 0o600 });

    await expect(journal.admit("turn-crashed", INTENT)).resolves.toBe(
      "unknown",
    );
  });

  it("refuses a journal root that is a symbolic link", async () => {
    await fs.mkdir(path.join(root, "elsewhere"), { mode: 0o700 });
    await fs.symlink(path.join(root, "elsewhere"), path.join(root, "turns"));
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
    });

    await expect(journal.admit("turn-a", INTENT)).rejects.toThrow(
      "PROVIDER_TURN_JOURNAL_ROOT_UNTRUSTED",
    );
  });

  it("HR-006 keeps a record up to the exact retention boundary and drops it only past it, on a fake clock", async () => {
    const day = 24 * 60 * 60 * 1_000;
    const now = 1_800_000_000_000;
    const journal = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
      now: () => now,
    });
    await journal.admit("turn-kept", INTENT);
    await journal.admit("turn-dropped", INTENT);
    // Written 30 days ago exactly, and one millisecond older than that.
    const boundary = new Date(now - 30 * day);
    await fs.utimes(recordFile("turn-kept"), boundary, boundary);
    const past = new Date(now - 30 * day - 1);
    await fs.utimes(recordFile("turn-dropped"), past, past);

    const restarted = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
      now: () => now,
    });
    await expect(restarted.admit("turn-new", INTENT)).resolves.toBe("admitted");
    // Still protected: the same identity is a replay, another intent a
    // conflict; nothing runs twice inside the window.
    await expect(restarted.admit("turn-kept", INTENT)).resolves.toBe(
      "replayed",
    );
    await expect(restarted.admit("turn-kept", OTHER_INTENT)).resolves.toBe(
      "conflict",
    );
    await expect(fs.access(recordFile("turn-dropped"))).rejects.toThrow();
  });

  it("drops records older than the retention window on the next start", async () => {
    const now = Date.now();
    await new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
    }).admit("turn-old", INTENT);
    const old = new Date(now - 31 * 24 * 60 * 60 * 1_000);
    await fs.utimes(recordFile("turn-old"), old, old);

    const restarted = new PrivateProviderTurnJournal({
      root: path.join(root, "turns"),
      now: () => now,
    });
    await expect(restarted.admit("turn-new", INTENT)).resolves.toBe("admitted");
    await expect(fs.access(recordFile("turn-old"))).rejects.toThrow();
  });
});

// The shared fixture states the record bytes and the classification of every
// file a reader may meet, so another implementation can be held to them.
describe("provider turn records as tests/fixtures/provider-turn-records.json states them", () => {
  const sha256 = (value: string) =>
    createHash("sha256").update(value).digest("hex");
  const turns = () => path.join(root, "turns");
  const journal = () => new PrivateProviderTurnJournal({ root: turns() });
  const mode = async (file: string) =>
    ((await fs.lstat(file)).mode & 0o777).toString(8).padStart(4, "0");

  it.each(records.vectors)(
    "writes one record for a request: $name",
    async (vector) => {
      const provider = await startCodexChatGptProvider({
        ready: () => true,
        model: "chatgpt",
        token: "record-vector-test-token",
        owner: localOwner({ journal: journal() }),
        conversation: {
          run: async (_input, observer) => {
            await observer.onTextDelta({
              sequence: 1,
              delta: "ok",
              text: "ok",
              observedCharacters: 2,
            });
            return {
              state: "completed",
              code: null,
              outputText: "ok",
              observedProvider: "chatgpt-web",
              observedModel: null,
              observedMode: null,
            };
          },
        },
      });
      try {
        const response = await fetch(`${provider.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer record-vector-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify(vector.request),
        });
        expect(await response.text()).toContain("response.completed");
      } finally {
        await provider.close();
      }

      expect(turnKey(vector.identity)).toBe(vector.key);
      expect(turnTag(vector.identity)).toBe(vector.turnTag);
      expect(
        canonicalJson({
          model: vector.request.model,
          input: vector.request.input,
          tools: vector.request.tools,
        }),
      ).toBe(vector.intent);
      expect(sha256(vector.intent)).toBe(vector.intentSha256);
      expect(`${sha256(vector.key)}.json`).toBe(vector.file);
      expect(await fs.readdir(turns())).toEqual([vector.file]);
      const file = path.join(turns(), vector.file);
      expect(await fs.readFile(file)).toEqual(Buffer.from(vector.content));
      expect(await mode(file)).toBe(records.record.fileMode);
      expect(await mode(turns())).toBe(records.record.directoryMode);
    },
  );

  it("gives a vector marked as the same request the same record", () => {
    for (const vector of records.vectors) {
      if (!("sameAs" in vector)) continue;
      const original = records.vectors.find(
        (other) => other.name === vector.sameAs,
      );
      expect([vector.file, vector.content]).toEqual([
        original?.file,
        original?.content,
      ]);
    }
  });

  it.each(records.reading.cases)(
    "reads an existing record: $name",
    async (entry) => {
      // Mode 0000 does not stop the superuser.
      if (entry.mode === "0000" && process.getuid?.() === 0) return;
      await fs.mkdir(turns(), { mode: 0o700 });
      const file = recordFile("turn-read");
      const target = path.join(root, "target.json");
      if (entry.kind === "directory") {
        await fs.mkdir(file, { mode: 0o700 });
      } else if (entry.kind === "symlink") {
        if (typeof entry.content === "string") {
          await fs.writeFile(target, entry.content, { mode: 0o600 });
        }
        await fs.symlink(target, file);
      } else {
        await fs.writeFile(file, entry.content ?? "");
        await fs.chmod(file, Number.parseInt(entry.mode ?? "0600", 8));
      }

      await expect(
        journal().admit("turn-read", records.reading.intentSha256),
      ).resolves.toBe(entry.expect);

      // Reading changes nothing, whatever it concluded.
      if (entry.kind === "file") {
        expect(await mode(file)).toBe(entry.mode);
        await fs.chmod(file, 0o600);
        expect(await fs.readFile(file, "utf8")).toBe(entry.content);
      }
      if (entry.kind === "symlink") {
        expect((await fs.lstat(file)).isSymbolicLink()).toBe(true);
        await expect(
          fs.readFile(target, "utf8").catch(() => null),
        ).resolves.toBe(entry.content);
      }
    },
  );

  it.each(records.retention.cases)(
    "keeps or prunes at the retention edge: $name",
    async (entry) => {
      const now = 1_800_000_000_000;
      await journal().admit("turn-aged", INTENT);
      const written = new Date(now - entry.ageMilliseconds);
      await fs.utimes(recordFile("turn-aged"), written, written);
      const restarted = new PrivateProviderTurnJournal({
        root: turns(),
        now: () => now,
      });

      // The repeat itself prunes first: past the window it is admitted as
      // new, and would be submitted a second time.
      await expect(restarted.admit("turn-aged", INTENT)).resolves.toBe(
        entry.expect === "kept" ? "replayed" : "admitted",
      );
    },
  );

  it("prunes once per start and only names that are records", async () => {
    let now = 1_800_000_000_000;
    const aged = new Date(now - records.retention.milliseconds - 1);
    await fs.mkdir(turns(), { mode: 0o700 });
    const foreign = ["notes.txt", `${"A".repeat(64)}.json`, "a.json"];
    for (const name of foreign) {
      await fs.writeFile(path.join(turns(), name), "");
      await fs.utimes(path.join(turns(), name), aged, aged);
    }
    const running = new PrivateProviderTurnJournal({
      root: turns(),
      now: () => now,
    });
    await running.admit("turn-first", INTENT);
    await fs.utimes(recordFile("turn-first"), aged, aged);
    now += records.retention.milliseconds;

    await expect(running.admit("turn-first", INTENT)).resolves.toBe("replayed");
    expect(await fs.readdir(turns())).toEqual(expect.arrayContaining(foreign));
  });

  // Makes one step of the next record write or removal fail, once.
  function breakStep(step: string): void {
    const open = fs.open.bind(fs);
    const failed = () =>
      Promise.reject(new Error(`INJECTED_${step.toUpperCase()}`));
    if (step === "unlink") {
      vi.spyOn(fs, "unlink").mockImplementationOnce(failed);
      return;
    }
    vi.spyOn(fs, "open").mockImplementation(
      async (file, flags, permissions) => {
        const directory = String(file) === turns();
        if (step === "open" && !directory) return failed();
        if (step === "directoryOpen" && directory) return failed();
        const handle = await open(file, flags, permissions);
        if (step === "directorySync" && directory) {
          vi.spyOn(handle, "sync").mockImplementation(failed);
        }
        if (directory) return handle;
        if (step === "write") {
          vi.spyOn(handle, "writeFile").mockImplementation(failed);
        }
        if (step === "writePart") {
          vi.spyOn(handle, "writeFile").mockImplementation(async (data) => {
            await handle.write(String(data).slice(0, 20));
            return failed();
          });
        }
        if (step === "fileSync") {
          vi.spyOn(handle, "sync").mockImplementation(failed);
        }
        if (step === "fileClose") {
          const close = handle.close.bind(handle);
          vi.spyOn(handle, "close").mockImplementation(async () => {
            await close();
            return failed();
          });
        }
        return handle;
      },
    );
  }

  async function onDisk(key: string): Promise<string> {
    let text: string;
    try {
      text = await fs.readFile(recordFile(key), "utf8");
    } catch (error) {
      if ((error as NodeJS.ErrnoException).code === "ENOENT") return "absent";
      throw error;
    }
    const complete = JSON.stringify({ schema: 1, intentSha256: INTENT });
    if (text === complete) return "complete";
    if (text === "") return "empty";
    return complete.startsWith(text) ? "partial" : "other";
  }

  it.each(records.writeFailures)(
    "rejects an admission whose $step fails, leaving the record $disk",
    async ({ step, disk, repeat }) => {
      const writer = journal();
      breakStep(step);
      await expect(writer.admit("turn-a", INTENT)).rejects.toThrow(
        `INJECTED_${step.toUpperCase()}`,
      );
      vi.restoreAllMocks();

      expect(await onDisk("turn-a")).toBe(disk);
      await expect(journal().admit("turn-a", INTENT)).resolves.toBe(repeat);
    },
  );

  it.each(records.releaseFailures)(
    "rejects a release whose $step fails, leaving the record $disk",
    async ({ step, disk, repeat }) => {
      const writer = journal();
      await writer.admit("turn-a", INTENT);
      breakStep(step);
      await expect(writer.release("turn-a")).rejects.toThrow(
        `INJECTED_${step.toUpperCase()}`,
      );
      vi.restoreAllMocks();

      expect(await onDisk("turn-a")).toBe(disk);
      await expect(journal().admit("turn-a", INTENT)).resolves.toBe(repeat);
    },
  );

  // What the host hears when the durable steps fail under the provider.
  it.each([
    ["write", "FAROL_TURN_STATE_UNKNOWN"],
    ["directorySync", "FAROL_TURN_ALREADY_SUBMITTED"],
  ])(
    "refuses a turn whose record %s fails before anything runs, then its repeat with %s",
    async (step, repeated) => {
      const run = vi.fn();
      const released = vi.fn();
      const provider = await startCodexChatGptProvider({
        ready: () => true,
        model: "chatgpt",
        token: "record-vector-test-token",
        owner: localOwner({
          journal: journal(),
          threads: Object.assign(new RouteBAdmission(), {
            hold: () => released,
          }),
        }),
        conversation: { run },
      });
      const post = () =>
        fetch(`${provider.baseUrl}/v1/responses`, {
          method: "POST",
          headers: {
            authorization: "Bearer record-vector-test-token",
            "content-type": "application/json",
          },
          body: JSON.stringify(records.vectors[0]!.request),
        });
      try {
        await fs.mkdir(turns(), { mode: 0o700 });
        breakStep(step);
        const first = await post();
        vi.restoreAllMocks();
        expect(first.status).toBe(503);
        await expect(first.json()).resolves.toEqual({
          error: { code: "FAROL_TURN_JOURNAL_UNAVAILABLE" },
        });
        const second = await post();
        expect(second.status).toBe(409);
        await expect(second.json()).resolves.toEqual({
          error: { code: repeated },
        });
        expect(run).not.toHaveBeenCalled();
        expect(released).toHaveBeenCalledTimes(2);
        expect(provider.diagnostics().activeTurns).toBe(0);
      } finally {
        await provider.close();
      }
    },
  );
});
