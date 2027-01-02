import type { WebContents } from "electron";
import type { ClaudeBridge } from "../engine/bridge/computer/claude";
import { channels } from "../ipc/channels";
import type { ClaudeState } from "../ipc/configuration/claude";

// A long read belongs to the pipe that began it. Even on restart, wait for
// that read to end before opening another, and never publish its late reply.
export function observeClaude(
  core: () => {
    backendAvailable: boolean;
    claude: Pick<ClaudeBridge, "observe">;
  } | null,
  window: () => Pick<WebContents, "send" | "isDestroyed"> | null,
) {
  function current() {
    const owner = core();
    return owner?.backendAvailable ? owner.claude : null;
  }

  let link: ReturnType<typeof current> = null;
  let generation = "0";
  let reading = false;
  let last: ClaudeState = "unavailable";
  let timer: ReturnType<typeof setInterval> | undefined;

  function publish(state: ClaudeState, replay = false) {
    if (!replay && state === last) return;
    last = state;
    const webContents = window();
    if (webContents && !webContents.isDestroyed())
      webContents.send(channels.claudeState, state);
  }

  function tick(replay = false) {
    const target = window();
    if (!target || target.isDestroyed()) {
      clearInterval(timer);
      timer = undefined;
      link = null;
      last = "unavailable";
      return;
    }
    const source = current();
    if (link !== source) {
      link = source;
      generation = "0";
      last = "unavailable";
      replay = true;
    }
    if (replay) publish(last, true);
    if (!source || reading) return;
    reading = true;
    void source.observe(generation).then((value) => {
      reading = false;
      if (source !== current() || source !== link) return;
      if (!value) {
        publish("unavailable");
        return;
      }
      if (BigInt(value.generation) < BigInt(generation)) return;
      generation = value.generation;
      publish(
        value.commandsUnconfirmed ||
          value.code === "CLAUDE_COMMAND_STOP_UNCONFIRMED"
          ? "commands-unconfirmed"
          : value.state,
      );
    });
  }

  return function watch() {
    timer ??= setInterval(tick, 500).unref();
    tick(true);
  };
}
