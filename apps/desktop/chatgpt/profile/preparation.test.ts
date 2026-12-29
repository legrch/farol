import { expect, it, vi } from "vitest";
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
it("holds an existing draft without navigating during a connection check", async () => {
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
  const preparation = createProfilePreparation(live, {
    navigate,
    runScript,
    observationGeneration: () => 7,
  });
  const candidate = { webContents: {} } as ChatGptRouteSurface;
  const result = await preparation.prepareCheckProfile(candidate, 100, 7);
  expect(result.refusal).toBe("CHATGPT_COMPOSER_DRAFT_PRESENT");
  expect(runScript).toHaveBeenCalledOnce();
  expect(navigate).not.toHaveBeenCalled();
});
