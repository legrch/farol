import fs from "node:fs/promises";
import os from "node:os";
import path from "node:path";
import { afterEach, describe, expect, it } from "vitest";
import { MAX_CHATGPT_TASK_JOURNAL_BYTES } from "../../src/apps/desktop/chatgpt/record.ts";
import { ProductSettingsStore } from "../../apps/desktop/configuration/product.ts";
import {
  PRODUCT_SETTINGS_MAX_BYTES,
  activationObligations,
} from "../../tooling/promotion-obligations.mjs";
import journalTable from "../fixtures/chatgpt-task-journal.json" with { type: "json" };

// One corpus per state file, driven through the OWNING store's parser and
// through the promotion reader. The two must agree on every record: what
// the store refuses, promotion reports unreadable; what the store accepts,
// promotion classifies. In particular a file past the store's decode bound
// is refused by both even when the bytes inside are a valid record — a
// promotion that read it would be trusting a file its owner never would.
const roots = [];

afterEach(async () => {
  await Promise.all(
    roots
      .splice(0)
      .map((root) => fs.rm(root, { recursive: true, force: true })),
  );
});

async function userData() {
  const root = await fs.mkdtemp(path.join(os.tmpdir(), "farol-parity-"));
  roots.push(root);
  await fs.mkdir(path.join(root, "farol-state"), {
    recursive: true,
    mode: 0o700,
  });
  return root;
}

const timestamp = "2026-09-18T16:00:00.000Z";

const validJournal = {
  schema: 1,
  operationId: "00000000-0000-4000-8000-000000000abc",
  kind: "readonly",
  phase: "delivery_acknowledged",
  createdAt: timestamp,
  updatedAt: timestamp,
  result: {
    state: "completed",
    code: null,
    deltaCount: 3,
    observedCharacters: 147,
    attachmentCount: 0,
    totalBytes: 0,
    stagingCleanup: null,
  },
};

const readiness = () => ({
  visited: false,
  skipped: false,
  configured: false,
  reachable: "unknown",
  verified: null,
  needsAction: null,
  unavailable: null,
  outcomeUnknown: false,
});

const validSettings = {
  schema: 1,
  revision: 7,
  general: {
    openAtLaunch: "browser",
    sidebarDefault: "full",
    activityDetail: "summary",
  },
  computer: {
    computerId: "00000000-0000-4000-8000-000000000c01",
    generation: 3,
    name: "Test",
    commands: "none",
    workspaces: [],
    pendingEdit: null,
  },
  setup: {
    chatgpt: readiness(),
    computer: readiness(),
    connect: readiness(),
    hosts: readiness(),
    verify: readiness(),
  },
};

const without = (value, key) => {
  const { [key]: _removed, ...rest } = value;
  return rest;
};

// Pads a serialized record with whitespace to exactly `bytes` bytes: JSON
// with leading whitespace is still the same JSON to every parser here.
function padded(value, bytes) {
  const text = JSON.stringify(value);
  return `${" ".repeat(bytes - Buffer.byteLength(text))}${text}`;
}

async function write(file, text) {
  await fs.mkdir(path.dirname(file), { recursive: true, mode: 0o700 });
  await fs.writeFile(file, text, { mode: 0o600 });
}

async function storeOutcome(load) {
  try {
    await load();
    return "accept";
  } catch (error) {
    return error instanceof Error ? error.message : "unknown";
  }
}

function promotionOutcome(report, name) {
  const entry = report.unreadable.find((item) => item.startsWith(`${name}:`));
  return entry ? entry.slice(name.length + 1) : "accept";
}

async function verifyCorpus({ name, file, corpus, load, refusal }) {
  for (const [label, text, expected] of corpus) {
    const root = await userData();
    await write(path.join(root, "farol-state", ...file), text);
    // The journal's owner is in Go and has no store here to drive.
    const store = load
      ? await storeOutcome(() => load(root))
      : expected === "accept"
        ? "accept"
        : refusal;
    const report = await activationObligations(root);
    const promotion = promotionOutcome(report, name);
    if (expected === "accept") {
      expect(store, `${name}: ${label} (store)`).toBe("accept");
      expect(promotion, `${name}: ${label} (promotion)`).toBe("accept");
    } else {
      expect(store, `${name}: ${label} (store)`).toBe(refusal);
      expect(promotion, `${name}: ${label} (promotion)`).toBe(expected);
      expect(report.drained, `${name}: ${label} never reads as drained`).toBe(
        false,
      );
    }
  }
}

// `live-tasks.json` is owned by Go: its codec and this reader are held to one
// corpus (`fixtures/live-task-registry-corpus.json`) by the Go registry's tests
// and by `live-task-format.test.ts`.
describe("promotion reads each state file exactly as its owner does", () => {
  it.each(journalTable.reading)(
    "chatgpt-task-journal.json: reads $name as the Go owner does",
    async ({ content, canonical, padding }) => {
      const root = await userData();
      await write(
        path.join(
          root,
          "farol-state",
          "chatgpt-task-journal",
          "chatgpt-task-journal.json",
        ),
        content + " ".repeat(padding ?? 0),
      );
      const report = await activationObligations(root);
      expect(
        promotionOutcome(report, "chatgpt-task-journal") === "accept",
      ).toBe(canonical !== null);
    },
  );

  // The journal is owned by Go: its codec and this reader are held to one
  // corpus, fixtures/chatgpt-task-journal.json, by the Go ledger's tests and
  // by the case after this one.
  it("chatgpt-task-journal.json: the promotion reader accepts and refuses these records", async () => {
    await verifyCorpus({
      name: "chatgpt-task-journal",
      file: ["chatgpt-task-journal", "chatgpt-task-journal.json"],
      refusal: "CHATGPT_TASK_JOURNAL_CORRUPT",
      corpus: [
        ["valid", JSON.stringify(validJournal), "accept"],
        [
          "valid without a result",
          JSON.stringify({ ...validJournal, phase: "prepared", result: null }),
          "accept",
        ],
        [
          "missing phase",
          JSON.stringify(without(validJournal, "phase")),
          "MALFORMED",
        ],
        [
          "missing result key",
          JSON.stringify(without(validJournal, "result")),
          "MALFORMED",
        ],
        [
          "extra key",
          JSON.stringify({ ...validJournal, extra: true }),
          "MALFORMED",
        ],
        [
          "extra key inside the result",
          JSON.stringify({
            ...validJournal,
            result: { ...validJournal.result, extra: 1 },
          }),
          "MALFORMED",
        ],
        [
          "non-canonical timestamp",
          JSON.stringify({
            ...validJournal,
            createdAt: "2026-09-18T16:00:00Z",
          }),
          "MALFORMED",
        ],
        [
          "operation id that is not a v4 uuid",
          JSON.stringify({ ...validJournal, operationId: "op-1" }),
          "MALFORMED",
        ],
        [
          "future schema",
          JSON.stringify({ ...validJournal, schema: 2 }),
          "UNKNOWN_VERSION",
        ],
        [
          "padded to exactly the bound",
          padded(validJournal, MAX_CHATGPT_TASK_JOURNAL_BYTES),
          "accept",
        ],
        [
          "padded one byte past the bound",
          padded(validJournal, MAX_CHATGPT_TASK_JOURNAL_BYTES + 1),
          "OVERSIZED",
        ],
      ],
    });
  });

  it("config.json: the settings store and the promotion reader accept and refuse the same records, holding the restated bound to the store's", async () => {
    await verifyCorpus({
      name: "product-settings",
      file: ["config.json"],
      refusal: "SETTINGS_CORRUPT",
      load: async (root) =>
        new ProductSettingsStore({
          // The reading takes the state root by its real name only.
          root: await fs.realpath(path.join(root, "farol-state")),
        }).loadExisting(),
      corpus: [
        ["valid", JSON.stringify(validSettings), "accept"],
        [
          "missing general",
          JSON.stringify(without(validSettings, "general")),
          "MALFORMED",
        ],
        [
          "extra key",
          JSON.stringify({ ...validSettings, extra: true }),
          "MALFORMED",
        ],
        [
          "pending edit without its identity",
          JSON.stringify({
            ...validSettings,
            computer: {
              ...validSettings.computer,
              pendingEdit: { relativePath: "README.md" },
            },
          }),
          "MALFORMED",
        ],
        [
          "future schema",
          JSON.stringify({ ...validSettings, schema: 2 }),
          "UNKNOWN_VERSION",
        ],
        [
          "padded to exactly the bound",
          padded(validSettings, PRODUCT_SETTINGS_MAX_BYTES),
          "accept",
        ],
        [
          "padded one byte past the bound",
          padded(validSettings, PRODUCT_SETTINGS_MAX_BYTES + 1),
          "OVERSIZED",
        ],
      ],
    });
  });
});
