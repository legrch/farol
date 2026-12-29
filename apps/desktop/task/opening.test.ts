import { expect, it, vi } from "vitest";
import { fakeRegistry } from "../../../tests/support/tasks";
import { createOpening } from "./opening";

it("keeps an unknown first open in doubt through a refusal until another core reads", async () => {
  let go = fakeRegistry();
  const unavailable = {
    status: "unavailable",
    code: "TASK_STATE_UNAVAILABLE",
  } as const;
  const opening = createOpening(
    {
      registry: () => go,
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
  vi.spyOn(go, "open")
    .mockResolvedValueOnce({
      status: "unknown",
      code: "TASK_STATE_UNCONFIRMED",
      seen: null,
    })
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
