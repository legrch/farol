import { EventEmitter } from "node:events";
import { describe, expect, it, vi } from "vitest";
vi.mock("electron", () => ({
  BrowserWindow: class {},
  session: { fromPartition: vi.fn() },
}));
import { session } from "electron";
import { ChatGptRoute } from "./route";
import type { PhysicalBinding } from "../physical/api";
import * as pageScripts from "./scripts/physical/page";

function fixture(
  qualified = true,
  fixtureOrigin: string | null = null,
  physicalContentProfile?: pageScripts.PhysicalPageContentProfile,
) {
  const homeUrl = fixtureOrigin
    ? `${fixtureOrigin}/chatgpt`
    : "https://chatgpt.com/";
  const route = new ChatGptRoute({
    homeUrl,
    initialUrl: homeUrl,
    e2eOrigin: fixtureOrigin,
    parent: () => null,
    partition: "persist:farol-dev-chatgpt",
    windowPresentation: { mode: "hidden" },
    ...(physicalContentProfile ? { physicalContentProfile } : {}),
    ...(qualified
      ? { publicOutputProfile: "message-anchors-v1" as const }
      : {}),
  });
  let url = homeUrl;
  let nativeDestroyed = false;
  const nativeSession = {};
  const contents = Object.assign(new EventEmitter(), {
    id: 73,
    session: nativeSession,
    getURL: () => url,
    isDestroyed: () => nativeDestroyed,
    executeJavaScript: vi.fn(async (_script: string, _gesture: boolean) => ({
      readiness: "ready",
    })),
    setWindowOpenHandler: vi.fn(),
  });
  const surface = {
    webContents: contents,
    isDestroyed: () => false,
    destroy: vi.fn(() => {
      nativeDestroyed = true;
      contents.emit("destroyed");
    }),
    hide: vi.fn(),
    reveal: vi.fn(),
    focus: vi.fn(),
    loadURL: vi.fn(async (target: string) => {
      url = target;
    }),
  };
  Reflect.set(route, "routeWindow", surface);
  Reflect.set(route, "routeSession", nativeSession);
  Reflect.set(Reflect.get(route, "document"), "load", "loaded");
  const snapshot = (): PhysicalBinding => {
    const method = Reflect.get(
      Reflect.get(route, "physical"),
      "snapshot",
    ) as () => {
      binding: PhysicalBinding;
    };
    return method.call(route).binding;
  };
  const harden = () =>
    (
      Reflect.get(route, "hardenContents") as (
        c: typeof contents,
        ready: boolean,
      ) => void
    ).call(route, contents, true);
  return {
    route,
    surface,
    contents,
    homeUrl,
    snapshot,
    harden,
    navigate: (next: string) => {
      url = next;
    },
  };
}

describe("ChatGptRoute physical mechanics wiring (mock native port)", () => {
  it.each([
    [null, undefined, "message-anchors-v1"],
    [
      "http://127.0.0.1:41011",
      "farol-controlled-settled-segments-v1",
      "farol-controlled-settled-segments-v1",
    ],
  ] as const)(
    "binds route content profile %s/%s into the shared page policy",
    async (origin, selected, expected) => {
      const probe = vi.spyOn(pageScripts, "physicalPrepareProbeScript");
      try {
        const h = fixture(true, origin, selected);
        expect(
          await h.route.chatPhysical().prepare(
            {
              operationId: "prepare",
              target: { kind: "new-saved" },
              deadlineMillis: Date.now() + 5000,
            },
            () => true,
          ),
        ).toMatchObject({ state: "prepared" });
        expect(probe).toHaveBeenCalledExactlyOnceWith(h.snapshot(), {
          e2eOrigin: origin,
          contentProfile: expected,
        });
      } finally {
        probe.mockRestore();
      }
    },
  );
  it("refuses a controlled profile without its explicit loopback route", async () => {
    const h = fixture(true, null, "farol-controlled-settled-segments-v1");
    expect(
      await h.route.chatPhysical().prepare(
        {
          operationId: "prepare",
          target: { kind: "new-saved" },
          deadlineMillis: Date.now() + 5000,
        },
        () => true,
      ),
    ).toMatchObject({ state: "refused" });
    expect(h.contents.executeJavaScript).not.toHaveBeenCalled();
  });
  it("uses one facade per route and never allocates or focuses a surface", async () => {
    const h = fixture();
    expect(h.route.chatPhysical()).toBe(h.route.chatPhysical());
    const result = await h.route.chatPhysical().prepare(
      {
        operationId: "prepare",
        target: { kind: "new-saved" },
        deadlineMillis: Date.now() + 5_000,
      },
      () => true,
    );
    expect(result).toMatchObject({
      state: "prepared",
      binding: { phase: "home", conversationId: null, viewId: "73" },
    });
    expect(h.surface.loadURL).not.toHaveBeenCalled();
    expect(h.surface.focus).not.toHaveBeenCalled();
    expect(h.surface.reveal).not.toHaveBeenCalled();
    expect(h.contents.executeJavaScript).toHaveBeenCalledWith(
      expect.any(String),
      false,
    );
  });
  it("loads only the existing owned saved page, with no Task engine", async () => {
    const h = fixture();
    const task = vi.spyOn(h.route, "runReadonlyTask");
    expect(
      await h.route.chatPhysical().prepare(
        {
          operationId: "prepare",
          target: { kind: "owned-saved", conversationId: "actual-cid" },
          deadlineMillis: Date.now() + 5_000,
        },
        () => true,
      ),
    ).toMatchObject({
      state: "prepared",
      binding: { conversationId: "actual-cid" },
    });
    expect(h.surface.loadURL).toHaveBeenCalledExactlyOnceWith(
      "https://chatgpt.com/c/actual-cid",
    );
    expect(task).not.toHaveBeenCalled();
  });
  it("keeps the controlled fixture path in its qualified origin", async () => {
    const h = fixture(true, "http://127.0.0.1:41011");
    expect(
      await h.route.chatPhysical().prepare(
        {
          operationId: "prepare",
          target: { kind: "owned-saved", conversationId: "actual-cid" },
          deadlineMillis: Date.now() + 5_000,
        },
        () => true,
      ),
    ).toMatchObject({ state: "prepared" });
    expect(h.surface.loadURL).toHaveBeenCalledExactlyOnceWith(
      "http://127.0.0.1:41011/chatgpt/c/actual-cid",
    );
  });
  it("fails closed when the route has no qualified source profile", async () => {
    const h = fixture(false);
    expect(
      await h.route.chatPhysical().prepare(
        {
          operationId: "prepare",
          target: { kind: "new-saved" },
          deadlineMillis: Date.now() + 5_000,
        },
        () => true,
      ),
    ).toMatchObject({ state: "refused" });
    expect(h.contents.executeJavaScript).not.toHaveBeenCalled();
  });
  it("preserves document identity on SPA CID adoption, changing it on document load", () => {
    const h = fixture();
    h.harden();
    const before = h.snapshot();
    h.contents.emit(
      "did-start-navigation",
      {},
      "https://chatgpt.com/c/actual-cid",
      true,
      true,
    );
    h.navigate("https://chatgpt.com/c/actual-cid");
    h.contents.emit(
      "did-navigate-in-page",
      {},
      "https://chatgpt.com/c/actual-cid",
      true,
    );
    expect(h.snapshot()).toMatchObject({
      phase: "conversation",
      documentGeneration: before.documentGeneration,
    });
    h.contents.emit("did-start-navigation", {}, h.homeUrl, false, true);
    h.navigate(h.homeUrl);
    Reflect.set(Reflect.get(h.route, "document"), "load", "loaded");
    expect(h.snapshot().documentGeneration).toBe(before.documentGeneration + 1);
  });
  it("confirms disposal only from the captured WebContents destruction event/readback", async () => {
    const h = fixture();
    const binding = h.snapshot();
    expect(
      await h.route.chatPhysical().dispose(
        {
          operationId: "dispose",
          binding,
          deadlineMillis: Date.now() + 5_000,
        },
        () => true,
      ),
    ).toMatchObject({ state: "destroyed", destroyedWebContentsId: "73" });
    expect(h.surface.destroy).toHaveBeenCalledOnce();
    expect(h.contents.listenerCount("destroyed")).toBe(0);
    expect(Reflect.get(h.route, "routeWindow")).toBeNull();
  });
  it("does not convert route disposal's void return into a destruction witness", async () => {
    const h = fixture();
    vi.spyOn(h.route, "dispose").mockImplementation(() => {
      Reflect.set(h.route, "routeWindow", null);
    });
    const binding = h.snapshot();
    expect(
      await h.route
        .chatPhysical()
        .dispose(
          { operationId: "dispose", binding, deadlineMillis: Date.now() + 20 },
          () => true,
        ),
    ).toMatchObject({ state: "unconfirmed" });
    expect(h.contents.listenerCount("destroyed")).toBe(0);
    expect(h.surface.destroy).not.toHaveBeenCalled();
  });
});

describe("closing a route's window", () => {
  const HOME = "https://chatgpt.com/";
  const CONVERSATION = "https://chatgpt.com/c/abcdef123456";

  // What the route says of its conversation when the owner closes the window.
  function closedOn(initialUrl: string, page: string): (string | null)[] {
    const told: (string | null)[] = [];
    const nativeSession = {};
    vi.mocked(session.fromPartition).mockReturnValue(nativeSession as never);
    let url = initialUrl;
    const contents = Object.assign(new EventEmitter(), {
      id: 73,
      session: nativeSession,
      getURL: () => url,
      isDestroyed: () => false,
      setWindowOpenHandler: vi.fn(),
    });
    let closing = () => {};
    let closed = () => {};
    const route = new ChatGptRoute({
      homeUrl: HOME,
      initialUrl,
      e2eOrigin: null,
      parent: () => null,
      partition: "persist:farol-dev-chatgpt",
      onClosed: (conversationUrl) => told.push(conversationUrl),
      surfaceFactory: () =>
        ({
          kind: "window",
          webContents: contents,
          isDestroyed: () => false,
          onPageTitleUpdated: () => {},
          onClosing: (listener: () => void) => (closing = listener),
          onClosed: (listener: () => void) => (closed = listener),
          // The load is left pending: only the window's end matters here.
          loadURL: () => new Promise<void>(() => {}),
        }) as never,
    });
    Reflect.set(route, "routeSession", nativeSession);
    void (
      Reflect.get(route, "openRouteWindow") as (
        reveal: boolean,
      ) => Promise<unknown>
    ).call(route, false);
    url = page;
    closing();
    closed();
    return told;
  }

  it.each([
    "https://chatgpt.com/auth/login",
    "https://chatgpt.com/gpts",
    "about:blank",
  ])("leaves the conversation it had where the page is %s", (page) => {
    vi.useFakeTimers();
    try {
      expect(closedOn(CONVERSATION, page)).toEqual([CONVERSATION]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("tells the conversation the page shows, and none where it had none", () => {
    vi.useFakeTimers();
    try {
      expect(closedOn(HOME, CONVERSATION)).toEqual([CONVERSATION]);
      expect(closedOn(HOME, "https://chatgpt.com/gpts")).toEqual([null]);
    } finally {
      vi.useRealTimers();
    }
  });
});

// The embedded ChatGPT page as the owner meets it: opened through the surface
// factory, over native doubles that emit what Electron emits.
function embeddedPage(loading?: Promise<void>) {
  const states: string[] = [];
  const surfaces: ReturnType<typeof surface>[] = [];
  let online: "up" | "down" | "stalled" | "redirect-refused" = "up";
  // What the shell would read at the moment each state is published.
  const lost: [string, boolean][] = [];
  const onSignInOutcome = vi.fn();
  const revealed: boolean[] = [];
  vi.mocked(session.fromPartition).mockReturnValue({
    setPermissionRequestHandler: vi.fn(),
    setPermissionCheckHandler: vi.fn(),
    on: vi.fn(),
  } as never);
  function surface() {
    let url = "";
    const closed: (() => void)[] = [];
    const contents = Object.assign(new EventEmitter(), {
      getURL: () => url,
      isDestroyed: () => false,
      setWindowOpenHandler: vi.fn(),
      executeJavaScript: vi.fn(async () => ({})),
      navigationHistory: {
        canGoBack: () => false,
        canGoForward: () => false,
      },
    });
    const move = (next: string) => {
      contents.emit("did-start-navigation", {}, next, false, true);
      url = next;
      contents.emit("did-navigate", {}, next);
    };
    return {
      kind: "embedded" as const,
      webContents: contents,
      isDestroyed: () => false,
      loadURL: vi.fn(async (target: string) => {
        if (online === "stalled" || online === "redirect-refused") {
          contents.emit("did-start-navigation", {}, target, false, true);
          url = target;
          if (online === "stalled") await new Promise(() => {});
          throw new Error("ERR_ABORTED");
        }
        if (online === "down") {
          contents.emit("did-start-navigation", {}, target, false, true);
          contents.emit("did-fail-load", {}, -106, "", target, true);
          throw new Error("ERR_INTERNET_DISCONNECTED");
        }
        move(target);
        if (loading) await loading;
      }),
      hide: vi.fn(),
      reveal: vi.fn(() => {
        revealed.push(route.pageLost());
      }),
      focus: vi.fn(),
      setTitle: vi.fn(),
      destroy: vi.fn(() => {
        for (const listener of closed) listener();
      }),
      onPageTitleUpdated: vi.fn(),
      onClosing: vi.fn(),
      onClosed: vi.fn((listener: () => void) => closed.push(listener)),
      move,
      crash: () => contents.emit("render-process-gone"),
    };
  }
  const route = new ChatGptRoute({
    homeUrl: "https://chatgpt.com/",
    initialUrl: "https://chatgpt.com/",
    e2eOrigin: null,
    parent: () => null,
    surfaceFactory: () => {
      surfaces.push(surface());
      return surfaces.at(-1)! as never;
    },
    onLoadStateChanged: (state) => {
      states.push(state);
      lost.push([state, route.pageLost()]);
    },
    onSignInOutcome,
  });
  return {
    route,
    states,
    surfaces,
    page: () => surfaces.at(-1)!,
    network: (up: boolean | "stalled" | "redirect-refused") =>
      (online = up === true ? "up" : up === false ? "down" : up),
    lost,
    revealed,
    onSignInOutcome,
  };
}

const CONVERSATION = "https://chatgpt.com/c/abcdefgh-1234";

it.each(["before", "after"] as const)(
  "keeps a preload hidden when the page finishes %s the opening promise",
  async (timing) => {
    let release!: () => void;
    const h = embeddedPage(new Promise<void>((resolve) => (release = resolve)));
    const preload = h.route.preload();
    const page = h.page();
    if (timing === "after") {
      release();
      await preload;
    }
    h.states.length = 0;
    page.webContents.emit("did-finish-load");
    await vi.waitFor(() => expect(h.states).toContain("loaded"));
    expect(page.reveal).not.toHaveBeenCalled();
    release();
    await expect(preload).resolves.toEqual({ status: "opened" });
    expect(page.reveal).not.toHaveBeenCalled();
    expect(page.focus).not.toHaveBeenCalled();
    await expect(h.route.open()).resolves.toEqual({ status: "opened" });
    expect(page.reveal).toHaveBeenCalled();
    expect(page.focus).toHaveBeenCalled();
  },
);

it("promotes a preload on explicit open while the load is pending", async () => {
  let release!: () => void;
  const h = embeddedPage(new Promise<void>((resolve) => (release = resolve)));
  const preload = h.route.preload();
  const page = h.page();
  expect(page.reveal).not.toHaveBeenCalled();
  const opened = h.route.open();
  expect(page.reveal).toHaveBeenCalledOnce();
  page.webContents.emit("did-finish-load");
  await vi.waitFor(() => expect(page.reveal).toHaveBeenCalledTimes(2));
  release();
  await expect(preload).resolves.toEqual({ status: "opened" });
  await expect(opened).resolves.toEqual({ status: "opened" });
  expect(h.surfaces).toHaveLength(1);
  expect(page.loadURL).toHaveBeenCalledOnce();
});

describe("the embedded page when something goes wrong", () => {
  it("has no page to show after a failed load or a crash", async () => {
    const h = embeddedPage();
    h.network(false);
    await expect(h.route.open()).resolves.toEqual({ status: "unreachable" });
    expect(h.route.pageLost()).toBe(true);
    h.network(true);
    await expect(h.route.retryFailedOpen()).resolves.toEqual({
      status: "opened",
    });
    expect(h.route.pageLost()).toBe(false);
    h.page().crash();
    expect(h.route.pageLost()).toBe(true);
    expect(h.states.at(-1)).toBe("failed");
  });

  it("is reloaded on the conversation it was showing", async () => {
    const h = embeddedPage();
    await h.route.open();
    h.page().move(CONVERSATION);
    h.page().webContents.emit("did-finish-load");
    h.page().crash();
    await h.route.retryFailedOpen();
    expect(h.surfaces).toHaveLength(2);
    expect(h.page().loadURL).toHaveBeenCalledWith(CONVERSATION);
  });

  it.each([
    ["opening it", (route: ChatGptRoute) => route.retryFailedOpen()],
    ["signing in again", (route: ChatGptRoute) => route.openForSignIn("x")],
  ])("can be had by %s after a sign-in found no network", async (_n, again) => {
    const h = embeddedPage();
    h.network(false);
    await h.route.openForSignIn("Sign in");
    h.network(true);
    await expect(again(h.route)).resolves.toEqual({ status: "opened" });
  });

  it("is told and reloadable while it does not respond", async () => {
    const h = embeddedPage();
    await h.route.open();
    h.page().webContents.emit("unresponsive");
    expect([h.route.pageLost(), h.states.at(-1)]).toEqual([true, "failed"]);
    h.page().webContents.emit("responsive");
    expect([h.route.pageLost(), h.states.at(-1)]).toEqual([false, "loaded"]);
    h.page().webContents.emit("unresponsive");
    await h.route.retryFailedOpen();
    expect(h.surfaces).toHaveLength(2);
    expect(h.route.pageLost()).toBe(false);
  });

  it("stays loaded after a navigation that ends without a new page", async () => {
    const h = embeddedPage();
    await h.route.open();
    // A download, or a redirect the policy refused: nothing commits.
    h.page().webContents.emit(
      "did-start-navigation",
      {},
      "https://chatgpt.com/backend-api/files/1",
      false,
      true,
    );
    expect(h.route.loadState()).toBe("failed");
    h.page().webContents.emit("did-stop-loading");
    expect([h.route.loadState(), h.states.at(-1)]).toEqual([
      "loaded",
      "loaded",
    ]);
  });

  it("is loaded anew within a sign-in whose page it lost", async () => {
    const h = embeddedPage();
    await h.route.openForSignIn("Sign in");
    h.page().crash();
    await expect(h.route.openForSignIn("Sign in")).resolves.toEqual({
      status: "opened",
    });
    expect(h.surfaces).toHaveLength(2);
    expect(h.onSignInOutcome).not.toHaveBeenCalled();
    expect(h.route.pageLost()).toBe(false);
  });

  it("is lost by the time a refused first redirect is published", async () => {
    const h = embeddedPage();
    h.network("redirect-refused");
    await h.route.open();
    expect(h.lost.at(-1)).toEqual(["failed", true]);
  });

  it("is lost by the time an opening that never ends is published", async () => {
    vi.useFakeTimers({
      toFake: ["setTimeout", "clearTimeout", "performance"],
    });
    try {
      const h = embeddedPage();
      h.network("stalled");
      const opened = h.route.open();
      await vi.advanceTimersByTimeAsync(60_000);
      await expect(opened).resolves.toEqual({ status: "unreachable" });
      expect(h.lost.at(-1)).toEqual(["failed", true]);
      h.page().move("https://chatgpt.com/");
      h.page().webContents.emit("dom-ready");
      expect(h.lost.at(-1)).toEqual(["loaded", false]);
    } finally {
      vi.useRealTimers();
    }
  });

  it("is not lost while a new page is being revealed", async () => {
    const h = embeddedPage();
    await h.route.open();
    h.network(false);
    h.page().move(CONVERSATION);
    h.page().crash();
    h.network(true);
    await h.route.retryFailedOpen();
    expect(h.revealed).toEqual([false, false]);
  });

  it("responds again once another document takes its place", async () => {
    const h = embeddedPage();
    await h.route.open();
    h.page().webContents.emit("unresponsive");
    h.page().webContents.emit("did-navigate-in-page", {}, CONVERSATION, true);
    expect(h.states.at(-1)).toBe("failed");
    h.page().move(CONVERSATION);
    h.page().webContents.emit("dom-ready");
    expect(h.lost.at(-1)).toEqual(["loaded", false]);
  });

  it.each([
    "https://auth.openai.com/log-in?state=one-time",
    "https://chatgpt.com/api/auth/callback?code=one-time",
  ])("is not reloaded on the sign-in step %s", async (step) => {
    const h = embeddedPage();
    await h.route.open();
    h.page().move(step);
    h.page().crash();
    await h.route.retryFailedOpen();
    expect(h.page().loadURL).toHaveBeenCalledWith("https://chatgpt.com/");
  });

  it("is loaded anew by Try again within a sign-in", async () => {
    const h = embeddedPage();
    await h.route.openForSignIn("Sign in");
    h.page().crash();
    expect(h.route.reloadPage()).toBe(true);
    await vi.waitFor(() => expect(h.surfaces).toHaveLength(2));
    expect(h.route.pageLost()).toBe(false);
  });

  it.each(["updateAdmission", "taskInFlight"])(
    "says Try again did nothing and keeps the page while %s",
    async (field) => {
      const h = embeddedPage();
      await h.route.open();
      h.page().crash();
      Object.assign(h.route, { [field]: true });
      expect(h.route.reloadPage()).toBe(false);
      expect(h.page().destroy).not.toHaveBeenCalled();
      expect(h.surfaces).toHaveLength(1);
    },
  );
});
