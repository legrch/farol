import { expect, it, vi } from "vitest";
import { monotonicNow } from "../clock";
import type { LiveRoute } from "../surface/live";
import type { ChatGptRouteSurface } from "../surface/surface";
import { createProfilePreparation } from "./preparation";

const homeUrl = "https://chatgpt.com/";
const live: LiveRoute = {
  options: {
    homeUrl,
    initialUrl: homeUrl,
    e2eOrigin: null,
    parent: () => null,
  },
  surface: () => null,
  owns: () => false,
  loaded: () => false,
  loadFailed: () => false,
  awaitingCommit: () => false,
  documentGeneration: () => 1,
  physicalGeneration: () => 1,
  disposing: () => false,
};
it("holds an existing draft and navigates nowhere", async () => {
  const candidate = {
    isDestroyed: () => false,
    webContents: {
      getURL: () => `${homeUrl}?temporary-chat=true`,
      mainFrame: null,
    },
  } as unknown as ChatGptRouteSurface;
  const navigate = vi.fn(async () => {});
  const runScript = vi.fn(async () => ({
    composerReady: true,
    draftPresent: true,
    temporary: true,
    personalized: false,
    personalizationReady: false,
    instant: true,
    modelReady: true,
  }));
  const preparation = createProfilePreparation(
    { ...live, surface: () => candidate },
    {
      navigate,
      runScript,
      observationGeneration: () => 7,
    },
  );
  const result = await preparation.prepareInstantProfile(
    candidate,
    true,
    monotonicNow() + 1_000,
    7,
  );
  expect(result).toBe("CHATGPT_COMPOSER_DRAFT_PRESENT");
  expect(runScript).toHaveBeenCalledOnce();
  expect(navigate).not.toHaveBeenCalled();
});
