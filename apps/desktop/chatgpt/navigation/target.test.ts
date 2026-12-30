import { describe, expect, it } from "vitest";
import {
  CONVERSATION,
  contents,
  surface,
  type Surface,
} from "../../../../tests/fixtures/route";
import { createManualTargets } from "./target";

function targetsHarness(input: { e2eOrigin?: string | null } = {}) {
  const page = contents(CONVERSATION, 11);
  const state = {
    surface: surface(page) as Surface | null,
    loaded: true,
    generation: 4,
  };
  const targets = createManualTargets<Surface>({
    surface: () => state.surface,
    loaded: () => state.loaded,
    documentGeneration: () => state.generation,
    e2eOrigin: () => input.e2eOrigin ?? null,
  });
  return { page, state, targets };
}

describe("manual task target", () => {
  it("pins a loaded allowed document and stays current until anything moves", () => {
    const { page, state, targets } = targetsHarness();
    const current = targets.captureTarget();
    expect(current).not.toBeNull();
    expect(current?.()).toBe(true);

    state.generation = 5;
    expect(current?.()).toBe(false);
    state.generation = 4;
    expect(current?.()).toBe(true);

    page.url = `${CONVERSATION}2`;
    expect(current?.()).toBe(false);
    page.url = CONVERSATION;

    state.loaded = false;
    expect(current?.()).toBe(false);
    state.loaded = true;

    page.destroyed = true;
    expect(current?.()).toBe(false);
    page.destroyed = false;

    const original = state.surface;
    state.surface = surface(page);
    expect(current?.()).toBe(false);
    state.surface = original;
    expect(current?.()).toBe(true);

    original?.destroy();
    expect(current?.()).toBe(false);
  });

  it("pins nothing without a live, loaded, allowed document", () => {
    const missing = targetsHarness();
    missing.state.surface = null;
    expect(missing.targets.captureTarget()).toBeNull();

    const notLoaded = targetsHarness();
    notLoaded.state.loaded = false;
    expect(notLoaded.targets.captureTarget()).toBeNull();

    const surfaceGone = targetsHarness();
    surfaceGone.state.surface?.destroy();
    expect(surfaceGone.targets.captureTarget()).toBeNull();

    const contentsGone = targetsHarness();
    contentsGone.page.destroyed = true;
    expect(contentsGone.targets.captureTarget()).toBeNull();

    const foreign = targetsHarness();
    foreign.page.url = "https://example.com/";
    expect(foreign.targets.captureTarget()).toBeNull();
  });
});
