// What the host, the page, the task and the record get when an answer of the
// turn owner never comes or is rejected. The provider and the conversation runner
// are real; the owner, the page, the relay and the task are stand-ins.
import { subscribe, unsubscribe } from "node:diagnostics_channel";
import type { IncomingMessage, ServerResponse } from "node:http";
import { afterEach, describe, expect, it, vi } from "vitest";
import { claimedSurfaces } from "../../../tests/support/owner";

import type { ChatGptTaskObserver } from "../../../src/apps/desktop/chatgpt/route";
import { losingOwner, wrapped } from "../../../tests/support/owner";
import {
  admittedCompaction,
  chatGptTaskConversation,
  type RouteBToolRelay,
} from "../runtime/route";
import {
  startCodexChatGptProvider,
  type CodexChatGptProviderRuntime,
} from "./chatgpt";
import { ANSWER_MS } from "./ask";
import { localOwner, RouteBAdmission } from "../../../tests/support/turns";
import type { RouteTurnOwner } from "./owner";

const DEADLINE_MS = 60;
const LIFETIME_MS = 15 * 60 * 1_000;
const UNKNOWN = "FAROL_TURN_STATE_UNKNOWN";
const HOW = ["never", "rejects"] as const;

type Invoke = Parameters<RouteBToolRelay["openTurn"]>[0]["invoke"];
type Page = (
  observer: ChatGptTaskObserver,
  invoke: () => Promise<unknown>,
) => Promise<void>;

const answers: Page = async (observer) => {
  await observer.onTextDelta!({
    sequence: 1,
    delta: "Answer",
    text: "Answer",
    observedCharacters: 6,
  });
};

let provider: CodexChatGptProviderRuntime | null = null;

// Holds back the fifteen minutes of a turn: the answer fires them.
function lifetime(): () => void {
  let expire: () => void = () => undefined;
  const real = globalThis.setTimeout;
  vi.spyOn(globalThis, "setTimeout").mockImplementation(((
    fire: () => void,
    ms?: number,
  ) => {
    if (ms !== LIFETIME_MS) return real(fire, ms);
    expire = fire;
    return real(() => undefined, 0);
  }) as unknown as typeof setTimeout);
  return () => expire();
}

afterEach(async () => {
  await provider?.close();
  provider = null;
  vi.restoreAllMocks();
});

async function compose(
  wrap: (inner: RouteTurnOwner) => RouteTurnOwner,
  options: Readonly<{
    page?: Page;
    refuse?: boolean;
    // A test that holds an answer back keeps the real deadline.
    answerMs?: number;
  }> = {},
) {
  const records = new Set<string>();
  const release = vi.fn(async (key: string) => {
    records.delete(key);
  });
  const threads = new RouteBAdmission();
  const local = localOwner({
    threads,
    journal: {
      admit: async (key) => {
        if (records.has(key)) return "replayed";
        records.add(key);
        return "admitted";
      },
      release,
    },
  });
  const owner = wrap(local);
  const settled: string[] = [];
  const acknowledged = vi.fn();
  const pages = vi.fn();
  const surfaceFor = vi.fn();
  let invoke: Invoke | null = null;
  const conversation = chatGptTaskConversation(
    claimedSurfaces(async () => {
      surfaceFor();
      if (options.refuse) {
        return { ok: false as const, code: "TASK_CAPACITY_REACHED" };
      }
      // What the page run made of the turn, told when the run is over.
      let state = "failed_before_submit";
      return {
        ok: true as const,
        ended: () => void settled.push(state),
        surface: {
          runReadonlyTask: async (_prompt, _attachments, observer) => {
            pages();
            await (options.page ?? answers)(observer, () =>
              invoke!({
                name: "exec_command",
                namespace: null,
                arguments: { cmd: "one" },
              } as unknown as Parameters<Invoke>[0]),
            );
            state = "completed";
            return {
              state: "completed" as const,
              code: null,
              deltaCount: 1,
              observedCharacters: 6,
              outputText: "Answer",
            };
          },
        },
      };
    }),
    {
      openTurn: (input) => {
        invoke = input.invoke;
        return {
          ticket: "1".repeat(64),
          binding: "2".repeat(64),
          close: () => undefined,
        } as unknown as ReturnType<RouteBToolRelay["openTurn"]>;
      },
    },
  );
  const compact = vi.fn(async () => ({
    ok: false as const,
    error: {
      code: "HOST_COMPACTION_REQUEST_INVALID" as const,
      retry: "never" as const,
    },
  }));
  provider = await startCodexChatGptProvider({
    ready: () => true,
    model: "chatgpt",
    token: "lost-answer-test-token",
    conversation,
    owner,
    answerMs: options.answerMs ?? DEADLINE_MS,
    compaction: {
      ...admittedCompaction({ compact }, owner, DEADLINE_MS),
      prepareTurn: async () => ({
        ok: true,
        value: { trustedContext: null, delivered: acknowledged },
      }),
    },
  });
  const post = (
    body: unknown,
    pathname = "/v1/responses",
    signal: AbortSignal | null = null,
  ) =>
    fetch(`${provider!.baseUrl}${pathname}`, {
      signal,
      method: "POST",
      headers: {
        authorization: "Bearer lost-answer-test-token",
        "content-type": "application/json",
      },
      body: JSON.stringify(body),
    });
  return {
    post,
    provider,
    local,
    records,
    release,
    settled,
    acknowledged,
    pages,
    surfaceFor,
    compact,
  };
}

function request(turnId = "turn", input?: unknown[], tools = false) {
  return {
    model: "chatgpt",
    stream: true,
    input: input ?? [
      {
        type: "message",
        role: "user",
        content: [{ type: "input_text", text: turnId }],
      },
    ],
    tools: tools
      ? [
          {
            type: "function",
            name: "exec_command",
            description: "Fixture only.",
            parameters: {
              type: "object",
              properties: { cmd: { type: "string" } },
              required: ["cmd"],
              additionalProperties: false,
            },
            strict: true,
          },
        ]
      : [],
    client_metadata: {
      session_id: "thread",
      thread_id: "thread",
      turn_id: turnId,
      root_turn_id: turnId,
    },
  };
}

// An answer held back until the test lets it go, or loses it.
function held() {
  let open!: () => void;
  let lose!: () => void;
  const answer = new Promise<void>((resolve, reject) => {
    open = resolve;
    lose = () => reject(new Error("OWNER_ANSWER_LOST"));
  });
  return { answer, open, lose };
}

// An owner that decides at once and holds back its answer to `method`.
function holding(
  method: string,
  until: Promise<void>,
  asked: (readonly [string, readonly unknown[]])[],
) {
  let applied = false;
  return {
    applied: () => applied,
    names: () => asked.map(([name]) => name),
    wrap: (inner: RouteTurnOwner) =>
      wrapped(inner, async (name, question, args) => {
        asked.push([name, args]);
        const answer = await question(...args);
        if (name === method) {
          applied = true;
          await until;
        }
        return answer;
      }),
  };
}

// Lets the provider's server see and answer a few requests.
async function trips(of: CodexChatGptProviderRuntime) {
  for (let trip = 0; trip < 3; trip += 1) {
    await (
      await fetch(`${of.baseUrl}/v1/models`, {
        headers: { authorization: "Bearer lost-answer-test-token" },
      })
    ).text();
  }
}

// Follows the next turn's response until the provider's own side of it is closed:
// only then does the provider know that the host left. An answer on another
// connection does not prove that.
function hostGone(): () => Promise<void> {
  const responses: ServerResponse[] = [];
  const started = (message: unknown) => {
    const { request, response } = message as {
      request: IncomingMessage;
      response: ServerResponse;
    };
    if (request.url === "/v1/responses") responses.push(response);
  };
  subscribe("http.server.request.start", started);
  return async () => {
    unsubscribe("http.server.request.start", started);
    expect(responses).toHaveLength(1);
    await vi.waitFor(
      () => expect(responses.every(({ destroyed }) => destroyed)).toBe(true),
      { timeout: 10_000 },
    );
  };
}

// The function call a response ended with.
async function issuedCall(response: Response) {
  return (await response.text())
    .split("\n")
    .filter((line) => line.startsWith("data: "))
    .map((line) => JSON.parse(line.slice(6)) as { item?: object })
    .map((event) => event.item as Record<string, unknown> | undefined)
    .filter((item) => item?.type === "function_call")
    .at(-1)!;
}

const continuation = (call: Record<string, unknown>) =>
  request("turn", [
    call,
    { type: "function_call_output", call_id: call.call_id, output: "done" },
  ]);

const failures = (body: string) =>
  body.match(/^event: response\.failed$/gmu)?.length ?? 0;

async function failedWith(response: Response): Promise<string | undefined> {
  return /"status":"failed","error":\{"code":"([A-Z_]+)","message":"\1"\}/u.exec(
    await response.text(),
  )?.[1];
}

describe.each(HOW)("an owner answer that %s", (how) => {
  it.each(["receive", "admit"] as const)(
    "to %s refuses the request as unknown and runs nothing",
    async (method) => {
      const lost = losingOwner(method, how, true);
      const route = await compose(lost.wrap);

      const response = await route.post(request());

      expect(response.status).toBe(409);
      await expect(response.json()).resolves.toEqual({
        error: { code: UNKNOWN },
      });
      expect(route.surfaceFor).not.toHaveBeenCalled();
      // What the owner decided stands: nothing is given up by a guess.
      expect(route.local.held("thread")).toBe(true);
      expect(route.release).not.toHaveBeenCalled();
      expect(route.records.size).toBe(method === "admit" ? 1 : 0);
      expect(lost.asked).not.toContain("abandon");
      expect(lost.asked.filter((name) => name === method)).toHaveLength(1);
    },
  );

  it("to claim asks no task, runs no page and keeps the record", async () => {
    const lost = losingOwner("claim", how, true);
    const route = await compose(lost.wrap);

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      UNKNOWN,
    );

    expect(route.surfaceFor).not.toHaveBeenCalled();
    expect(route.pages).not.toHaveBeenCalled();
    expect(route.release).not.toHaveBeenCalled();
    expect(route.records.size).toBe(1);
  });

  it("to start settles the task as nothing sent, runs no page and keeps the record", async () => {
    const lost = losingOwner("start", how, true);
    const route = await compose(lost.wrap);

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      UNKNOWN,
    );

    expect(route.pages).not.toHaveBeenCalled();
    expect(route.settled).toEqual(["failed_before_submit"]);
    expect(route.release).not.toHaveBeenCalled();
    expect(route.local.held("thread")).toBe(false);
  });

  it("to refuse is not the task's refusal and releases no record", async () => {
    const lost = losingOwner("refuse", how);
    const route = await compose(lost.wrap, { refuse: true });

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      UNKNOWN,
    );

    expect(route.release).not.toHaveBeenCalled();
    expect(route.records.size).toBe(1);
  });

  it("to deliver refuses the page's output and ends the turn unknown", async () => {
    const lost = losingOwner("deliver", how);
    let refused = "";
    const route = await compose(lost.wrap, {
      page: async (observer, invoke) => {
        await answers(observer, invoke).catch((error: Error) => {
          refused = error.message;
        });
      },
    });

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      UNKNOWN,
    );

    expect(refused).toBe(UNKNOWN);
    expect(route.acknowledged).not.toHaveBeenCalled();
    expect(route.release).not.toHaveBeenCalled();
    expect(route.pages).toHaveBeenCalledTimes(1);
  });

  it("to broken keeps the stream's own code and releases nothing", async () => {
    const lost = losingOwner("broken", how);
    const route = await compose(lost.wrap, {
      page: async (observer) => {
        await observer.onTextDelta!({
          sequence: 9,
          delta: "x",
          text: "x",
          observedCharacters: 1,
        });
      },
    });

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      "FAROL_PROVIDER_STREAM_INVALID",
    );

    expect(route.acknowledged).not.toHaveBeenCalled();
    expect(route.release).not.toHaveBeenCalled();
  });

  it("to call gives the page no call and ends the turn unknown", async () => {
    const lost = losingOwner("call", how, true);
    let refused = "";
    const route = await compose(lost.wrap, {
      page: async (_observer, invoke) => {
        await invoke().catch((error: Error) => {
          refused = error.message;
        });
      },
    });

    const response = await route.post(request("turn", undefined, true));
    const body = await response.text();

    expect(body).toContain(UNKNOWN);
    expect(body).not.toContain("function_call");
    expect(refused).toBe(UNKNOWN);
    expect(route.provider.diagnostics().toolCalls).toBe(0);
    expect(route.provider.diagnostics().activeTurns).toBe(0);
    expect(route.release).not.toHaveBeenCalled();
  });

  it("to output refuses the continuation as unknown and gives the page no output", async () => {
    const lost = losingOwner("output", how, true);
    let outcome = "";
    const route = await compose(lost.wrap, {
      page: async (_observer, invoke) => {
        await invoke().then(
          () => {
            outcome = "output";
          },
          (error: Error) => {
            outcome = error.message;
          },
        );
      },
    });
    const first = await (
      await route.post(request("turn", undefined, true))
    ).text();
    const call = first
      .split("\n")
      .filter((line) => line.startsWith("data: "))
      .map((line) => JSON.parse(line.slice(6)) as { item?: object })
      .map((event) => event.item as Record<string, unknown> | undefined)
      .filter((item) => item?.type === "function_call")
      .at(-1)!;

    const continued = await route.post(
      request("turn", [
        call,
        { type: "function_call_output", call_id: call.call_id, output: "done" },
      ]),
    );

    expect(continued.status).toBe(409);
    await expect(continued.json()).resolves.toEqual({
      error: { code: UNKNOWN },
    });
    await vi.waitFor(() => expect(outcome).toBe(UNKNOWN));
    expect(route.release).not.toHaveBeenCalled();
    expect(route.pages).toHaveBeenCalledTimes(1);
  });

  it("to settle ends the response unknown, acknowledges nothing and frees no slot", async () => {
    const lost = losingOwner("settle", how);
    const route = await compose(lost.wrap);

    await expect(failedWith(await route.post(request()))).resolves.toBe(
      UNKNOWN,
    );

    expect(route.acknowledged).not.toHaveBeenCalled();
    expect(route.release).not.toHaveBeenCalled();
    const repeat = await route.post(request());
    await expect(repeat.json()).resolves.toEqual({
      error: { code: "FAROL_CONTINUATION_REQUIRED" },
    });
    expect(route.pages).toHaveBeenCalledTimes(1);
  });

  it("to end still tells the host why its turn ended, and leaves the slot to the owner", async () => {
    const expire = lifetime();
    let finish: () => void = () => undefined;
    const running = new Promise<void>((resolve) => {
      finish = resolve;
    });
    const lost = losingOwner("end", how);
    const route = await compose(lost.wrap, { page: () => running });
    const response = await route.post(request());
    await vi.waitFor(() => expect(route.pages).toHaveBeenCalled());

    expire();

    await expect(failedWith(response)).resolves.toBe("FAROL_TURN_EXPIRED");
    const repeat = await route.post(request());
    await expect(repeat.json()).resolves.toEqual({
      error: { code: "FAROL_CONTINUATION_REQUIRED" },
    });
    expect(route.release).not.toHaveBeenCalled();
    finish();
  });

  it("to close does not keep the provider from closing", async () => {
    const lost = losingOwner("close", how);
    const route = await compose(lost.wrap);

    await route.provider.close();

    expect(lost.asked).toContain("close");
    provider = null;
  });

  it("to summarize runs no summary", async () => {
    const lost = losingOwner("summarize", how, true);
    const route = await compose(lost.wrap);

    const response = await route.post(request(), "/v1/responses/compact");

    expect(response.status).toBe(422);
    await expect(response.json()).resolves.toEqual({
      error: { code: "FAROL_COMPACTION_STATE_FAILED" },
    });
    expect(route.compact).not.toHaveBeenCalled();
    expect(lost.asked).not.toContain("summarized");
  });

  it("to summarized still answers the summary and leaves the thread held", async () => {
    const lost = losingOwner("summarized", how);
    const route = await compose(lost.wrap);

    const response = await route.post(request(), "/v1/responses/compact");

    await expect(response.json()).resolves.toEqual({
      error: { code: "HOST_COMPACTION_REQUEST_INVALID" },
    });
    expect(route.local.held("thread")).toBe(true);
  });
});

describe("an owner that frees a slot late", () => {
  it("is heard before the host hears why its turn ended", async () => {
    const expire = lifetime();
    let free: () => void = () => undefined;
    const freeing = new Promise<void>((resolve) => {
      free = resolve;
    });
    const asked: string[] = [];
    const route = await compose(
      (inner) =>
        wrapped(inner, async (method, question, args) => {
          asked.push(method);
          if (method === "end") await freeing;
          return question(...args);
        }),
      { page: () => new Promise(() => undefined), answerMs: ANSWER_MS },
    );
    const response = await route.post(request());
    await vi.waitFor(() => expect(route.pages).toHaveBeenCalled());
    let heard = false;
    const ended = failedWith(response).then((code) => {
      heard = true;
      return code;
    });

    expire();
    await vi.waitFor(() => expect(asked).toContain("end"));
    for (let trip = 0; trip < 3; trip += 1) {
      await (
        await fetch(`${route.provider.baseUrl}/v1/models`, {
          headers: { authorization: "Bearer lost-answer-test-token" },
        })
      ).text();
    }

    expect(heard).toBe(false);
    free();
    await expect(ended).resolves.toBe("FAROL_TURN_EXPIRED");
  });
});

describe("an owner that issues a call late", () => {
  it("is told the page's end only after it answered the call", async () => {
    let answer: () => void = () => undefined;
    const answering = new Promise<void>((resolve) => {
      answer = resolve;
    });
    const asked: string[] = [];
    const route = await compose(
      (inner) =>
        wrapped(inner, async (method, question, args) => {
          asked.push(method);
          if (method === "call") await answering;
          return question(...args);
        }),
      {
        answerMs: ANSWER_MS,
        // The page ends without waiting for the call it asked for.
        page: async (_observer, invoke) => {
          void invoke().catch(() => undefined);
        },
      },
    );
    const response = await route.post(request("turn", undefined, true));
    await vi.waitFor(() => expect(asked).toContain("call"));
    for (let trip = 0; trip < 3; trip += 1) {
      await (
        await fetch(`${route.provider.baseUrl}/v1/models`, {
          headers: { authorization: "Bearer lost-answer-test-token" },
        })
      ).text();
    }

    expect(asked).not.toContain("settle");
    answer();
    await expect(response.text()).resolves.toContain("function_call");
    await vi.waitFor(() => expect(asked).toContain("settle"));
  });
});

describe.each(["claim", "start"] as const)(
  "a %s answer that arrives after the host side ended",
  (step) => {
    it.each(["close", "lost", "expired"] as const)(
      "runs no page (%s)",
      async (cause) => {
        const expire = lifetime();
        const gate = held();
        const owner = holding(step, gate.answer, []);
        const route = await compose(owner.wrap, { answerMs: ANSWER_MS });
        const host = new AbortController();
        const gone = cause === "lost" ? hostGone() : null;
        void route
          .post(request(), "/v1/responses", host.signal)
          .then((response) => response.text())
          .catch(() => undefined);
        await vi.waitFor(() => expect(owner.applied()).toBe(true));

        if (cause === "close") await route.provider.close();
        else if (cause === "expired") expire();
        else {
          host.abort();
          await gone!();
        }
        gate.open();

        await vi.waitFor(() => {
          expect(route.records.size).toBe(0);
          expect(route.local.held("thread")).toBe(false);
        });
        expect(route.pages).not.toHaveBeenCalled();
        // Before the claim is answered no task was asked for; an admitted one
        // is left as having sent nothing.
        expect(route.surfaceFor).toHaveBeenCalledTimes(
          step === "claim" ? 0 : 1,
        );
        expect(route.settled).toEqual(
          step === "claim" ? [] : ["failed_before_submit"],
        );
        expect(route.acknowledged).not.toHaveBeenCalled();
      },
    );
  },
);

describe("an output answer that is still out when the page returns", () => {
  // The page calls a tool and returns without its output, with the answer it
  // had delivered.
  async function returned(answerMs: number, gate: ReturnType<typeof held>) {
    const page = held();
    const owner = holding("output", gate.answer, []);
    const route = await compose(owner.wrap, {
      answerMs,
      page: async (observer, invoke) => {
        await answers(observer, invoke);
        void invoke().catch(() => undefined);
        await page.answer;
      },
    });
    const call = await issuedCall(
      await route.post(request("turn", undefined, true)),
    );
    const continued = route.post(continuation(call));
    await vi.waitFor(() => expect(owner.applied()).toBe(true));
    page.open();
    await vi.waitFor(() => expect(route.settled).toEqual(["completed"]));
    await trips(route.provider);
    expect(owner.names()).not.toContain("settle");
    return { route, owner, continued };
  }

  it.each(HOW)("and %s acknowledges nothing", async (how) => {
    const gate = held();
    const { route, owner, continued } = await returned(
      how === "never" ? 2_000 : ANSWER_MS,
      gate,
    );

    if (how === "rejects") gate.lose();

    const response = await continued;
    expect(response.status).toBe(409);
    await expect(response.json()).resolves.toEqual({
      error: { code: UNKNOWN },
    });
    await vi.waitFor(() => expect(owner.names()).toContain("settle"));
    await trips(route.provider);
    expect(route.acknowledged).not.toHaveBeenCalled();
  });

  it("and arrives is handed to the page before its end is told", async () => {
    const gate = held();
    const { route, owner, continued } = await returned(ANSWER_MS, gate);

    gate.open();

    await (await continued).text();
    await vi.waitFor(() => expect(owner.names()).toContain("settle"));
    expect(route.acknowledged).toHaveBeenCalledTimes(1);
  });

  it("is asked after the end was told only once that is answered", async () => {
    const gate = held();
    const owner = holding("settle", gate.answer, []);
    const route = await compose(owner.wrap, {
      answerMs: ANSWER_MS,
      page: async (observer, invoke) => {
        await answers(observer, invoke);
        void invoke().catch(() => undefined);
      },
    });
    const call = await issuedCall(
      await route.post(request("turn", undefined, true)),
    );
    await vi.waitFor(() => expect(owner.applied()).toBe(true));

    const continued = route.post(continuation(call));
    await trips(route.provider);
    expect(owner.names()).not.toContain("output");
    gate.open();

    await expect(failedWith(await continued)).resolves.toBe(
      "FAROL_PROVIDER_RESULT_INVALID",
    );
  });
});

describe.each(HOW)("a refusal the owner applied whose answer %s", (how) => {
  it("from refuse tells the host once that the turn is unknown", async () => {
    const lost = losingOwner("refuse", how, true);
    const route = await compose(lost.wrap, { refuse: true });

    const body = await (await route.post(request())).text();

    expect(failures(body)).toBe(1);
    expect(body).toContain(UNKNOWN);
    expect(route.release).toHaveBeenCalledTimes(1);
    expect(route.provider.diagnostics().activeTurns).toBe(0);
  });

  it("from claim on a busy thread tells the host the same", async () => {
    const route = await compose(
      (inner) =>
        wrapped(inner, async (method, question, args) => {
          const answer = await question(...args);
          const { kind } = (answer ?? {}) as { kind?: string };
          if (method !== "claim" || kind !== "refused") return answer;
          if (how === "rejects") throw new Error("OWNER_ANSWER_LOST");
          return new Promise(() => undefined);
        }),
      { page: () => new Promise(() => undefined) },
    );
    const first = route.post(request("first"));
    await vi.waitFor(() => expect(route.pages).toHaveBeenCalled());

    const body = await (await route.post(request("second"))).text();

    expect(failures(body)).toBe(1);
    expect(body).toContain(UNKNOWN);
    expect(route.release).toHaveBeenCalledTimes(1);
    expect(route.records.size).toBe(1);
    expect(route.provider.diagnostics().activeTurns).toBe(1);
    void first.then((response) => response.text()).catch(() => undefined);
  });
});

describe("a closing provider", () => {
  it("takes no new request while the owner has not answered the close", async () => {
    const gate = held();
    const owner = holding("close", gate.answer, []);
    const route = await compose(owner.wrap, { answerMs: ANSWER_MS });

    const closing = route.provider.close();
    await vi.waitFor(() => expect(owner.applied()).toBe(true));

    await expect(route.post(request())).rejects.toThrow();
    expect(owner.names()).not.toContain("receive");
    gate.open();
    await closing;
  });

  it.each(["receive", "admit"] as const)(
    "refuses a request still waiting for the owner's %s, and runs nothing",
    async (method) => {
      const gate = held();
      const owner = holding(method, gate.answer, []);
      const route = await compose(owner.wrap, { answerMs: ANSWER_MS });
      const posted = route.post(request());
      await vi.waitFor(() => expect(owner.applied()).toBe(true));

      const closing = route.provider.close();

      const response = await posted;
      expect(response.status).toBe(409);
      await expect(response.json()).resolves.toEqual({
        error: { code: "FAROL_PROVIDER_CLOSED" },
      });
      await closing;
      gate.open();
      await vi.waitFor(() => {
        expect(route.records.size).toBe(0);
        expect(route.local.held("thread")).toBe(false);
      });
      expect(owner.names()).not.toContain("claim");
      expect(route.surfaceFor).not.toHaveBeenCalled();
    },
  );
});
