import { afterEach, expect, it, vi } from "vitest";
import type { ComputerClaudeState } from "../engine/bridge/wire";
import { channels } from "../ipc/channels";
import { observeClaude } from "./claude";

afterEach(() => {
  vi.useRealTimers();
});

const ready = {
  generation: "42",
  state: "ready",
  commands: true,
  commandsUnconfirmed: false,
} as const;

function fixture() {
  vi.useFakeTimers();
  const send = vi.fn();
  const target = { send, isDestroyed: () => false };
  function backend() {
    return {
      backendAvailable: true,
      claude: {
        observe: vi
          .fn<(after: string) => Promise<ComputerClaudeState | null>>()
          .mockResolvedValue(null),
      },
    };
  }
  const state = { core: backend(), open: true };
  const watch = observeClaude(
    () => state.core,
    () => (state.open ? target : null),
  );
  return { state, send, backend, watch, observe: state.core.claude.observe };
}

it("waits for one read and discards the old pipe's reply after restart", async () => {
  const { state, send, watch, observe, backend } = fixture();
  let answer!: (value: ComputerClaudeState) => void;
  const pending = new Promise<ComputerClaudeState>((resolve) => {
    answer = resolve;
  });
  observe.mockResolvedValueOnce(ready).mockReturnValueOnce(pending);
  watch();
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "ready");
  expect(observe).toHaveBeenLastCalledWith("42");
  state.core = backend();
  const next = state.core.claude.observe;
  next.mockResolvedValueOnce({ ...ready, generation: "1", state: "off" });
  await vi.advanceTimersByTimeAsync(1500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "unavailable");
  expect(next).not.toHaveBeenCalled();
  answer({ ...ready, generation: "43" });
  await vi.advanceTimersByTimeAsync(500);
  expect(next).toHaveBeenCalledExactlyOnceWith("0");
  expect(send.mock.calls.map((call) => call[1])).toEqual([
    "unavailable",
    "ready",
    "unavailable",
    "off",
  ]);
  state.open = false;
  await vi.advanceTimersByTimeAsync(1000);
  expect(next).toHaveBeenCalledOnce();
});

it("keeps the newest generation, reports an unreadable answer and a lost core", async () => {
  const { watch, send, state, observe } = fixture();
  observe
    .mockResolvedValueOnce(ready)
    .mockResolvedValueOnce({ ...ready, generation: "41", state: "off" })
    .mockResolvedValueOnce(null)
    .mockResolvedValueOnce({ ...ready, commandsUnconfirmed: true })
    .mockResolvedValueOnce({
      ...ready,
      generation: "43",
      code: "CLAUDE_COMMAND_STOP_UNCONFIRMED",
    })
    .mockResolvedValueOnce({ ...ready, generation: "44" });
  watch();
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "ready");
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "unavailable");
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(
    channels.claudeState,
    "commands-unconfirmed",
  );
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(
    channels.claudeState,
    "commands-unconfirmed",
  );
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "ready");
  state.core.backendAvailable = false;
  await vi.advanceTimersByTimeAsync(500);
  expect(send).toHaveBeenLastCalledWith(channels.claudeState, "unavailable");
});
