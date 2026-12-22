// What the host, the page, the task and the record get when an answer of the
// turn owner never comes or is rejected. The provider, the conversation runner
// and today's owner are real; the page, the relay and the task are stand-ins.
import { afterEach, describe, expect, it, vi } from "vitest";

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
import { localOwner } from "./local";
import type { RouteTurnOwner } from "./owner";
import { RouteBAdmission } from "./threads";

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
    {
      surfaceFor: async () => {
        surfaceFor();
        if (options.refuse) {
          return { ok: false as const, code: "TASK_CAPACITY_REACHED" };
        }
        return {
          ok: true as const,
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
      },
      settled: (_thread, state) => {
        settled.push(state);
      },
    },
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
  const post = (body: unknown, pathname = "/v1/responses") =>
    fetch(`${provider!.baseUrl}${pathname}`, {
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

async function failedWith(response: Response): Promise<string | undefined> {
  return /"status":"failed","error":\{"code":"([A-Z_]+)"\}/u.exec(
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
