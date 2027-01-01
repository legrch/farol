import { expect, it } from "vitest";
import {
  applied,
  bound,
  previewFixture,
  retained,
  value,
  workspaceId,
} from "../../../../../tests/renderer/preview-fixture";
import {
  boundPreview,
  previewEvidence,
  sendableAgain,
  unresolvedPrepare,
  verifiedWorkspace,
} from "./model";

const of = (over: object = {}) => previewFixture(over).facade.getSnapshot();
const held = { readPreview: retained(), intents: applied };
const discardId = `chat-readonly:discard:${bound}`;
const gone = {
  ...applied,
  [discardId]: { id: discardId, state: "applied" },
};

it("offers only the verified read folder of this build", () => {
  expect(verifiedWorkspace(of(), workspaceId)).not.toBeNull();
  expect(verifiedWorkspace(of(), "other")).toBeNull();
  expect(verifiedWorkspace(of({ buildId: "other" }), workspaceId)).toBeNull();
});

it("keeps a preview bound to its revision, build and assessed row", () => {
  const snapshot = of(held);
  const configuration = snapshot.configuration;
  if (configuration?.status !== "ready" || !configuration.assessment)
    throw new Error("Missing assessment");
  const { assessment } = configuration;
  const row = assessment.folders[0]!;
  for (const change of [
    { buildId: "other" },
    { folders: [] },
    { folders: [{ ...row, workspaceId: "other" }] },
    { folders: [{ ...row, readCandidate: false }] },
  ])
    expect(
      boundPreview({
        ...snapshot,
        configuration: {
          ...configuration,
          assessment: { ...assessment, ...change },
        },
      }),
    ).toBeNull();
  const absent = { status: "ready" as const, settings: configuration.settings };
  expect(boundPreview({ ...snapshot, configuration: absent })).toBeNull();
  expect(
    boundPreview({
      ...snapshot,
      configuration: {
        ...configuration,
        settings: { ...configuration.settings, revision: 2 },
      },
    }),
  ).toBeNull();
});

it("binds a preview only to an applied prepare of this window", () => {
  expect(boundPreview(of(held))).not.toBeNull();
  expect(boundPreview(of({ ...held, intents: {} }))).toBeNull();
  expect(boundPreview(of({ ...held, status: "stale" }))).toBeNull();
  expect(boundPreview(of({ ...held, intents: gone }))).toBeNull();
});

it("leaves nothing of a discarded preview and keeps every other", () => {
  const evidence = { value };
  expect(previewEvidence(of({ evidence }))).toBe(evidence);
  expect(previewEvidence(of({ evidence, intents: gone }))).toBeNull();
  expect(unresolvedPrepare(of(held))).toBe(true);
  expect(unresolvedPrepare(of({ intents: gone }))).toBe(false);
});

it.each(["CHATGPT_TASK_IN_PROGRESS", "CHATGPT_TASK_PREVIEW_PENDING"])(
  "leaves the next prepare to the engine after %s",
  (code) => {
    const id = "chat-readonly:prepare:w:1:0";
    const intents = { [id]: { id, state: "refused" as const, code } };
    expect(unresolvedPrepare(of({ intents }))).toBe(false);
  },
);

it("allows another send only after a settled busy refusal", () => {
  const busy = {
    id: "s",
    code: "CHATGPT_CONVERSATION_BUSY",
    readPreview: {
      operationId: "operation",
      attemptId: "click",
      prepareIntention: "prepare",
      next: "busy" as const,
    },
  };
  expect(sendableAgain({ ...busy, state: "refused" })).toBe(true);
  expect(sendableAgain({ ...busy, state: "unknown" })).toBe(false);
  expect(sendableAgain({ id: "s", code: null, state: "refused" })).toBe(false);
});
