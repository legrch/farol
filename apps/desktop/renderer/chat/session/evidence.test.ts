import { describe, expect, it } from "vitest";
import type { Intent } from "../../contract/intent";
import { signInCheckToRetain, staleAutomaticSignInCheck } from "./evidence";
import {
  buildId as windowBuild,
  otherBuild,
  snapshot as windowOf,
} from "../../../../../tests/renderer/adopt-fixture";

describe("the check of an earlier sign-in", () => {
  const binding = { documentGeneration: 7, sequence: 1 };
  it.each([
    ["no prior check", {}, null],
    [
      "a prior check of this build whose verification applied",
      {
        setupSignInCheck: { buildId: windowBuild, binding },
        intents: {
          "settings:chatgpt.verify:": {
            id: "x",
            state: "applied",
            code: null,
          } as Intent,
        },
      },
      `${windowBuild}:7`,
    ],
    [
      "a prior check of another build",
      {
        setupSignInCheck: { buildId: otherBuild, binding },
        intents: {
          "settings:chatgpt.verify:": {
            id: "x",
            state: "applied",
            code: null,
          } as Intent,
        },
      },
      null,
    ],
    [
      "a prior check whose verification is not applied",
      {
        setupSignInCheck: { buildId: windowBuild, binding },
        intents: {
          "settings:chatgpt.verify:": {
            id: "x",
            state: "unknown",
            code: null,
          } as Intent,
        },
      },
      null,
    ],
    [
      "a prior check with no verification at all",
      { setupSignInCheck: { buildId: windowBuild, binding } },
      null,
    ],
  ])("staleAutomaticSignInCheck with %s", (_label, overrides, expected) =>
    expect(staleAutomaticSignInCheck(windowOf(overrides))).toBe(expected),
  );
});

describe("signInCheckToRetain", () => {
  const binding = { documentGeneration: 3, sequence: 1 };
  const observation = {
    observationId: "o",
    buildId: windowBuild,
    counter: 1,
    pending: false,
    state: "authenticated",
    binding,
  } as const;
  const applied: Intent = {
    id: "i",
    state: "applied",
    code: null,
    chatGptReadiness: {
      kind: "chatgpt.readiness",
      state: "authenticated",
      code: null,
    },
  };

  it("retains an authenticated, settled observation of this build", () =>
    expect(signInCheckToRetain(applied, observation, windowBuild)).toEqual({
      buildId: windowBuild,
      binding,
    }));
  it.each([
    [
      "a verification that did not apply",
      () =>
        signInCheckToRetain(
          { ...applied, state: "unknown" },
          observation,
          windowBuild,
        ),
    ],
    [
      "a readiness that is not authenticated",
      () =>
        signInCheckToRetain(
          {
            ...applied,
            chatGptReadiness: {
              kind: "chatgpt.readiness",
              state: "signed_out",
              code: "CHATGPT_SIGN_IN_REQUIRED",
            },
          },
          observation,
          windowBuild,
        ),
    ],
    [
      "no readiness",
      () =>
        signInCheckToRetain(
          { id: "i", state: "applied", code: null },
          observation,
          windowBuild,
        ),
    ],
    ["no observation", () => signInCheckToRetain(applied, null, windowBuild)],
    [
      "a signed-out observation",
      () =>
        signInCheckToRetain(
          applied,
          { ...observation, state: "signed_out" },
          windowBuild,
        ),
    ],
    [
      "a pending observation",
      () =>
        signInCheckToRetain(
          applied,
          { ...observation, pending: true },
          windowBuild,
        ),
    ],
    [
      "an observation without a binding",
      () =>
        signInCheckToRetain(
          applied,
          { ...observation, binding: null },
          windowBuild,
        ),
    ],
    [
      "an observation of another build",
      () => signInCheckToRetain(applied, observation, otherBuild),
    ],
    [
      "a window with no build",
      () => signInCheckToRetain(applied, observation, null),
    ],
  ])("retains nothing for %s", (_label, call) => expect(call()).toBeNull());
});
