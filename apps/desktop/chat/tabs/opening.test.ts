import { expect, it, vi } from "vitest";
import { fakeRegistry } from "../../../../tests/support/tasks";
import { createOpening } from "./opening";

const unavailable = {
  status: "unavailable",
  code: "TASK_STATE_UNAVAILABLE",
} as const;
const unknown = {
  status: "unknown",
  code: "TASK_STATE_UNCONFIRMED",
  seen: null,
} as const;

function openingOf(registry: () => ReturnType<typeof fakeRegistry>) {
  return createOpening(
    {
      registry,
      createLiveChatGptRoute: () => ({ dispose: vi.fn() }),
      liveTaskRoutes: new Map(),
      chatGptHomeUrl: () => "https://chatgpt.com/",
      selectedTaskId: () => "",
      setSelectedTaskId: vi.fn(),
      selectionMoved: vi.fn(),
      publishTasksState: vi.fn(),
    },
    {
      sealed: () => false,
      shownRevision: () => 0,
      ask: (client) => client.open(),
      unavailable,
      takeOver: vi.fn(),
    },
  );
}

it.each([
  ["unknown", false],
  ["unavailable", true],
] as const)(
  "asks again after two queued opens only as the last one ends: %s",
  async (last, due) => {
    const go = fakeRegistry();
    const opening = openingOf(() => go);
    vi.spyOn(go, "open")
      .mockResolvedValueOnce(unavailable)
      .mockResolvedValueOnce(last === "unknown" ? unknown : unavailable);
    let clock = 1_000;
    const now = vi.spyOn(performance, "now").mockImplementation(() => clock);
    try {
      const first = opening.request();
      const second = opening.request();
      expect((await first()).status).toBe("unavailable");
      expect((await second()).status).toBe(last);
      clock += 60_000;
      expect(opening.retryDue).toBe(due);
    } finally {
      now.mockRestore();
    }
  },
);

it("keeps an unknown first open in doubt through a refusal until another core reads", async () => {
  let go = fakeRegistry();
  const opening = openingOf(() => go);
  vi.spyOn(go, "open")
    .mockResolvedValueOnce(unknown)
    .mockResolvedValueOnce(unavailable);
  const first = opening.request();
  expect(opening.reached).toBe(false);
  expect((await first()).status).toBe("unknown");
  expect(opening.retryDue).toBe(false);
  expect((await opening.request()()).status).toBe("unavailable");
  expect(opening.held()).toBeNull();
  expect(opening.reached).toBe(true);
  expect(opening.unconfirmed).toBe(true);
  go = fakeRegistry();
  expect((await opening.request()()).status).toBe("done");
  expect(opening.unconfirmed).toBe(false);
  expect(opening.current()).toBe(go);
});
