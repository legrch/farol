import { expect, it, vi } from "vitest";
import {
  waitForConnectorCheckReadiness,
  prepareConnectorCheckDocument,
} from "./readiness";
import type { ChatGptSignInStatusObservation } from "../../../src/apps/desktop/chatgpt/route";

it("waits through initial page hydration without sending or reopening", async () => {
  let now = 0;
  const authenticated: ChatGptSignInStatusObservation = {
    state: "authenticated",
    binding: { sequence: 3, documentGeneration: 1 },
  };
  const route = {
    hasPendingReadinessDocument: () => false,
    open: vi.fn(async () => ({ status: "opened" as const })),
    observeSignInStatus: vi
      .fn<() => Promise<ChatGptSignInStatusObservation>>()
      .mockResolvedValueOnce({ state: "unknown", binding: null })
      .mockResolvedValue(authenticated),
    isCurrentSignInStatus: (v: ChatGptSignInStatusObservation) =>
      v === authenticated,
  };
  expect(
    await waitForConnectorCheckReadiness(route, () => true, {
      now: () => now,
      wait: async (ms) => {
        now += ms;
      },
      timeoutMs: 1000,
    }),
  ).toBe(true);
  expect(route.open).toHaveBeenCalledTimes(1);
  expect(route.observeSignInStatus).toHaveBeenCalledTimes(2);
});

it("stops after its original readiness budget or lifetime invalidation", async () => {
  let now = 0;
  const route = {
    hasPendingReadinessDocument: () => false,
    open: async () => ({ status: "opened" as const }),
    observeSignInStatus: vi.fn(async () => ({
      state: "unknown" as const,
      binding: null,
    })),
    isCurrentSignInStatus: () => false,
  };
  const timing = {
    now: () => now,
    wait: async (ms: number) => {
      now += ms;
    },
    timeoutMs: 300,
  };
  expect(await waitForConnectorCheckReadiness(route, () => true, timing)).toBe(
    false,
  );
  expect(route.observeSignInStatus).toHaveBeenCalledTimes(2);
  route.observeSignInStatus.mockClear();
  expect(await waitForConnectorCheckReadiness(route, () => false, timing)).toBe(
    false,
  );
  expect(route.observeSignInStatus).not.toHaveBeenCalled();
});

it("joins retained loading and negative hydration within one preflight", async () => {
  let now = 0,
    stage = 0;
  const positive: ChatGptSignInStatusObservation = {
    state: "authenticated",
    binding: { sequence: 2, documentGeneration: 2 },
  };
  const fresh: ChatGptSignInStatusObservation = {
    state: "authenticated",
    binding: { sequence: 4, documentGeneration: 3 },
  };
  const route = {
    open: vi
      .fn()
      .mockResolvedValueOnce({ status: "unreachable" })
      .mockResolvedValue({ status: "opened" }),
    hasPendingReadinessDocument: () => true,
    observeSignInStatus: vi
      .fn()
      .mockResolvedValueOnce({ state: "unknown", binding: null })
      .mockResolvedValueOnce(positive)
      .mockResolvedValueOnce({
        state: "signed_out",
        binding: { sequence: 5, documentGeneration: 3 },
      })
      .mockResolvedValue(fresh),
    isCurrentSignInStatus: (v: ChatGptSignInStatusObservation) =>
      v === (stage === 0 ? positive : fresh),
    openTemporaryChat: vi.fn(async () => {
      stage++;
      return { status: "opened" as const };
    }),
  };
  expect(
    await prepareConnectorCheckDocument(route, () => true, {
      now: () => now,
      wait: async (ms) => {
        now += ms;
      },
      timeoutMs: 1000,
    }),
  ).toEqual({ ready: true });
  expect(route.openTemporaryChat).toHaveBeenCalledOnce();
  expect(stage).toBe(1);
  expect(route.open).toHaveBeenCalledTimes(2);
  expect(route.observeSignInStatus).toHaveBeenCalledTimes(4);
});

it("gives the temporary page a fresh readiness budget after navigation", async () => {
  let now = 0;
  const positive: ChatGptSignInStatusObservation = {
    state: "authenticated",
    binding: { sequence: 1, documentGeneration: 1 },
  };
  const route = {
    open: vi.fn(async () => ({ status: "opened" as const })),
    hasPendingReadinessDocument: () => false,
    observeSignInStatus: vi.fn(async () => positive),
    isCurrentSignInStatus: (v: ChatGptSignInStatusObservation) =>
      v === positive,
    openTemporaryChat: vi.fn(async () => {
      now = 1000;
      return { status: "opened" as const };
    }),
  };
  expect(
    await prepareConnectorCheckDocument(route, () => true, {
      now: () => now,
      wait: async (ms) => {
        now += ms;
      },
      timeoutMs: 300,
    }),
  ).toEqual({ ready: true });
  expect(route.openTemporaryChat).toHaveBeenCalledOnce();
});
it.each(["permanent-negative", "invalidated", "protected-opener"])(
  "refuses %s without another temporary navigation",
  async (scenario) => {
    let now = 0,
      live = true;
    const positive: ChatGptSignInStatusObservation = {
      state: "authenticated",
      binding: { sequence: 1, documentGeneration: 1 },
    };
    const route = {
      open: vi.fn(async () => ({
        status:
          scenario === "protected-opener"
            ? ("unreachable" as const)
            : ("opened" as const),
      })),
      hasPendingReadinessDocument: () => false,
      observeSignInStatus: vi.fn(async () =>
        scenario === "permanent-negative"
          ? { state: "signed_out" as const, binding: null }
          : positive,
      ),
      isCurrentSignInStatus: (v: ChatGptSignInStatusObservation) =>
        v === positive,
      openTemporaryChat: vi.fn(async () => {
        if (scenario === "invalidated") live = false;
        return { status: "opened" as const };
      }),
    };
    expect(
      (
        await prepareConnectorCheckDocument(route, () => live, {
          now: () => now,
          wait: async (ms) => {
            now += ms;
          },
          timeoutMs: 300,
        })
      ).ready,
    ).toBe(false);
    expect(route.openTemporaryChat).toHaveBeenCalledTimes(
      ["permanent-negative", "protected-opener"].includes(scenario) ? 0 : 1,
    );
  },
);

it.each(["signed_out", "unknown"] as const)(
  "says whether a page that was not ready is signed out (%s)",
  async (state) => {
    let now = 0;
    const route = {
      open: vi.fn(async () => ({ status: "opened" as const })),
      hasPendingReadinessDocument: () => false,
      observeSignInStatus: vi.fn(async () => ({ state, binding: null })),
      isCurrentSignInStatus: () => false,
      openTemporaryChat: vi.fn(async () => ({ status: "opened" as const })),
    };
    const prepared = await prepareConnectorCheckDocument(route, () => true, {
      now: () => now,
      wait: async (ms) => {
        now += ms;
      },
      timeoutMs: 300,
    });
    expect(prepared).toEqual({
      ready: false,
      stage: "initial-readiness",
      ...(state === "signed_out" ? { signedOut: true } : {}),
    });
    expect(route.openTemporaryChat).not.toHaveBeenCalled();
  },
);
