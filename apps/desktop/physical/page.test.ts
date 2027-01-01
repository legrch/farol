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
} from "../chatgpt/scripts/physical/page";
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
        "46855:54a7e9ccb9e6f609612f0c73fbf26dd34d59134a2fc1ae9577c0f765c41db1d4",
      observeSegments:
        "46891:5d0dafdcfd88408bbdef75ea31d74c9bf0701507f77a699de4f151fc462d6451",
      prepare:
        "45961:d2504824176f1d431ff08cca201de98fc5ed46eb6bf0df8445f55effa24376a5",
      prepareAccount:
        "55082:503dcbf09e08d452627afa0aa94d1c7b47bf89a008d5be878517e80b2a5d9be3",
      send: "46975:dd5439db1a423d00f3d8a626bf96c770444dc85f7ea2c51d333352c1e923f16c",
      sendAccount:
        "56125:0d874f113b33df132376710bb12024731ec33ba3819f48d27869273058461d77",
      verify:
        "46297:d30e13110940eea0cc23e69e036ea2ae50c7db49540cadd666f25a1d1f53a95a",
      verifyAccount:
        "55447:ea5f0b09b41666efd402b9c485906b7502b4de2ea4aca7c3d3734760c59a65cb",
    });
  });
});
