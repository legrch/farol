import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, expect, it, vi } from "vitest";
import { DeepTestPrompt } from "./deep";
import type { RendererFacade, WindowSnapshot } from "./contract";

(
  globalThis as typeof globalThis & { IS_REACT_ACT_ENVIRONMENT: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const hosts: (() => Promise<void>)[] = [];
afterEach(async () => {
  for (const close of hosts.splice(0)) await close();
});
type Attempt = Readonly<{
  operationId: string;
  state: string;
  code: string | null;
}>;
// The window's facade: a status read publishes the attempts Go still holds,
// and an acknowledgement publishes what is left.
async function open(attempts: Attempt[], intents: object = {}) {
  let held = [...attempts];
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  hosts.push(async () => {
    await act(async () => root.unmount());
    host.remove();
  });
  const snapshot = () =>
    ({
      intents,
      evidence: {
        value: { kind: "chatgpt.deep-test-status", attempts: held },
      },
    }) as unknown as WindowSnapshot;
  const configure = vi.fn(async (command: unknown, _intention: string) => {
    const sent = command as { kind: string; operationId?: string };
    if (sent.kind === "chatgpt.ack-deep-test")
      held = held.filter((item) => item.operationId !== sent.operationId);
    return { id: "read", state: "applied" as const, code: null };
  });
  const facade = { configure } as unknown as RendererFacade;
  const render = () =>
    act(async () =>
      root.render(<DeepTestPrompt snapshot={snapshot()} facade={facade} />),
    );
  await render();
  await render();
  return { host, configure, render };
}

it("reads the earlier results itself, also while a run reply is pending", async () => {
  const id = "deep-test:run:44444444-4444-4444-8444-444444444444";
  const f = await open([], {
    [id]: { id, state: "pending", code: null, inFlight: true },
  });
  expect(f.configure.mock.calls.map(([command]) => command)).toEqual([
    { kind: "chatgpt.deep-test-status" },
  ]);
  expect(f.host.textContent).toContain("No earlier Full check is waiting.");
});

it.each([
  ["send_requested", null, "A Full check was sent to ChatGPT."],
  [
    "failed_before_submit",
    "CHATGPT_SIGN_IN_REQUIRED",
    "Full check was not sent. ChatGPT is signed out",
  ],
  [
    "outcome_unknown",
    "CHATGPT_TASK_INTERRUPTED",
    "Could not confirm whether a Full check was sent.",
  ],
])(
  "says a %s result in a sentence and settles it itself",
  async (state, code, sentence) => {
    const operationId = "55555555-5555-4555-8555-555555555555";
    const f = await open([{ operationId, state, code }]);
    expect(f.host.textContent).toContain(sentence);
    expect(f.host.textContent).not.toContain(operationId);
    expect(f.host.textContent).not.toContain(state);
    expect(f.host.textContent).not.toContain("Acknowledge");
    const acks = f.configure.mock.calls
      .map(([command]) => command)
      .filter(
        (command) =>
          (command as { kind: string }).kind === "chatgpt.ack-deep-test",
      );
    expect(acks).toEqual([{ kind: "chatgpt.ack-deep-test", operationId }]);
  },
);

it.each([
  ["CHATGPT_TASK_JOURNAL_FAILED", "Quit and reopen Farol."],
  [null, "Close this and open it again."],
])("says what to do when the read fails with %s", async (code, step) => {
  const host = document.createElement("div");
  document.body.append(host);
  const root = createRoot(host);
  hosts.push(async () => {
    await act(async () => root.unmount());
    host.remove();
  });
  const configure = vi.fn(async () => ({
    id: "read",
    state: code ? ("refused" as const) : ("unknown" as const),
    code,
  }));
  await act(async () =>
    root.render(
      <DeepTestPrompt
        snapshot={{ intents: {} } as unknown as WindowSnapshot}
        facade={{ configure } as unknown as RendererFacade}
      />,
    ),
  );
  expect(host.textContent).toContain(step);
});
