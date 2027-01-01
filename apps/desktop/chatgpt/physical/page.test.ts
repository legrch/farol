import { createHash } from "node:crypto";
import { describe, expect, it } from "vitest";
import type {
  PhysicalBinding,
  PhysicalDeclaration,
  PhysicalWitness,
} from "./api";
import {
  physicalObserveScript,
  physicalPrepareProbeScript,
  physicalSendScript,
  physicalVerifySendScript,
  type PhysicalPageObservation,
  type PhysicalPageSelection,
} from "../scripts/physical/page";
import { physicalPage } from "./page";

// The generated page scripts are evaluated inside the provider page, so moving
// their source between modules must not change one byte. These digests were
// taken from the builders before the page function left its original module.
const digest = (text: string) =>
  createHash("sha256").update(text).digest("hex");
const conversationId = "12345678-1234-4123-8123-123456789abc";
const binding: PhysicalBinding = {
  viewId: "view-1",
  viewGeneration: 1,
  documentGeneration: 2,
  partition: "persist:farol-dev-chatgpt",
  phase: "conversation",
  url: `https://chatgpt.com/c/${conversationId}`,
  conversationId,
};
const declaration: PhysicalDeclaration = {
  provider: "farol",
  alias: "chatgpt",
  accountId: "declared-account",
  modelId: "declared-model",
  effort: "declared-effort",
  mode: "declared-mode",
  connectorId: "declared-connector",
  connectorGrantId: "declared-grant",
  toolsEnabled: true,
};
const selection: PhysicalPageSelection = {
  requested: declaration,
  admitted: declaration,
  resolved: {
    selection: declaration,
    configSHA256: "a".repeat(64),
    translationId: "translation",
  },
  controls: {
    modelLabel: "Test model",
    effortLabel: "Light",
    modeLabel: null,
    connector: { id: "plugin_asdk_app_TEST", label: "Farol DEV" },
  },
  requiredControls: { model: true, effort: true, mode: false, connector: true },
};
const previous = { userTurnId: "user-1", replyId: "reply-1" };
const evidenceId = "11111111-1111-4111-8111-111111111111";
const witness: PhysicalWitness = {
  operationId: "operation-1",
  binding,
  deadlineMillis: 5000,
  evidenceId,
  intentDigest: "intent-1",
  previous,
  selection: {
    declared: selection,
    observed: {
      modelLabel: { state: "observed", source: "public-dom", value: "Test" },
      effortLabel: { state: "unknown", code: "not-exposed" },
      modeLabel: { state: "unknown", code: "unqualified" },
      connectorLabel: { state: "unknown", code: "not-exposed" },
    },
    observedAtMillis: 1,
    sourceProfile: "message-anchors-v1",
  },
};
const submission: PhysicalPageObservation["submission"] = {
  originBinding: binding,
  operationId: "operation-1",
  evidenceId,
  intentDigest: "intent-1",
  promptDigest: "b".repeat(64),
  baselineUserIds: ["user-0"],
  previous,
  selection,
};
const observation: PhysicalPageObservation = {
  binding,
  operationId: "operation-1",
  deadlineMillis: 5000,
  submission,
  correlation: { userTurnId: null, replyId: null },
};
const accountPolicy = {
  e2eOrigin: "http://127.0.0.1:4000",
  accountObservationProfile: "provider-session-v1",
  contentProfile: "farol-controlled-settled-segments-v1",
} as const;

const verifyInput = {
  binding,
  operationId: "operation-1",
  deadlineMillis: 5000,
  previous,
  intentDigest: "intent-1",
  selection,
};
const sendInput = {
  binding,
  operationId: "operation-1",
  deadlineMillis: 5000,
  witness,
  intentDigest: "intent-1",
  prompt: "hello",
};
const segments = "farol-controlled-settled-segments-v1";
const scripts: Readonly<Record<string, string>> = {
  prepare: physicalPrepareProbeScript(binding),
  prepareAccount: physicalPrepareProbeScript(binding, accountPolicy),
  verify: physicalVerifySendScript(verifyInput),
  verifyAccount: physicalVerifySendScript(verifyInput, accountPolicy),
  send: physicalSendScript(sendInput),
  sendAccount: physicalSendScript(sendInput, accountPolicy),
  observe: physicalObserveScript(observation),
  observeSegments: physicalObserveScript(observation, segments),
};

describe("physical page script text", () => {
  it("builds executable scripts rather than refusals for the fixtures", () => {
    for (const [name, script] of Object.entries(scripts)) {
      expect(script, name).toMatch(/^\(async function physicalPage|^\(\(/u);
      expect(script, name).not.toContain("PHYSICAL_INPUT_INVALID");
      expect(script, name).not.toContain("PHYSICAL_POLICY_INVALID");
    }
  });
  it("serializes the exported page function verbatim", () => {
    for (const [name, script] of Object.entries(scripts))
      expect(script.startsWith(`(${physicalPage.toString()})(`), name).toBe(
        true,
      );
  });
  it("keeps every generated script byte-identical", () => {
    expect(
      Object.fromEntries(
        Object.entries(scripts).map(([name, script]) => [
          name,
          `${script.length}:${digest(script)}`,
        ]),
      ),
    ).toEqual({
      observe:
        "47888:5762bdde82011ad1561ca986e210dbe5e13b5c485fcf607c2dff90eb14e82572",
      observeSegments:
        "47924:d252cc9515e9f9f0c9e17c2563c4aa15bf5c3643c0417f027f886b9e6dc42f27",
      prepare:
        "46994:bd1b59ceb9cfde5bf179951b57f301d2f456c3c1537f059dd0a173f56a8aa83a",
      prepareAccount:
        "56115:d8d394bc11409eceb9ad26bd5b75027189af523b470cb598c94785c54e19cb60",
      send: "48008:fa126407c33c886c3a5ac29d72da296be4a345d4d2df4d4efe4151c90f9bef19",
      sendAccount:
        "57158:7e31abff5600cdc6b3935fa05496de76f528c508f4c170c915860c46630f9408",
      verify:
        "47330:e358ddc58fc84aa1077c67897c149722ab22c013da02ff86b933e42a26ebe7c4",
      verifyAccount:
        "56480:c1e6acafa80b6f4df7a2705a0a5511d9fab0bba292386c20b395b8b017456802",
    });
  });
});
