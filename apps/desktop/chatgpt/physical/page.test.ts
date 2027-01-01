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
        "47935:2dfdd116ce7592dd29a6beb28e96f7ce1b59a450a49ceb36eacb275541b61e1d",
      observeSegments:
        "47971:876972fc714ea38389be66d0b28a20c626be99f89a18648c64d04585be49f944",
      prepare:
        "47041:751882dc1168e179503ab0fa2664e45466ce2cf86362d9d5dc35702d44053a6f",
      prepareAccount:
        "56162:fddbf56b22e390df96465692d7b32c296bd9ed1b42dc5c240fffe3aac4a8a6b3",
      send: "48055:bf7cb24afef3628a396c7df6bd2fec539987449d6a8345bf110d25bdc49f68f5",
      sendAccount:
        "57205:a631ee9a58bbfc08c3252b857c99ba23299889459dbb966a21b0c92c21c28af4",
      verify:
        "47377:1fadf41214d09597db8d36935e857928d9de6db5195a7ef24775006d04933e47",
      verifyAccount:
        "56527:3d9a222fdfdbf6b2acc264b46b7097945b17bf22171f8145fb90de60a2e79411",
    });
  });
});
