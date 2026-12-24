// What the window says when a task, update or self-test command is refused.
// Each is pressed through its own control and answered with every code of its
// closed vocabulary. The page has to say something new, a code's own sentence
// where one is written, and nothing that asks to repeat an unknown outcome.
import { act } from "react";
import { describe, expect, it, vi } from "vitest";
import {
  mappedOperationCodes,
  mappedOperationOutcome,
} from "../../apps/desktop/renderer/operation-outcomes";
import { SelfTestResponseSchema } from "../../apps/desktop/renderer/diagnostic";
import {
  ProductTaskCommandResultSchema,
  type ProductTask,
} from "../../src/modules/chat/contract/product-task";
import { updateOutcomeUnresolved } from "../../src/modules/release/contract/installed";
import { taskFailure } from "../../src/ui/renderer/outcome";
import { taskActionFeedback } from "../../src/ui/renderer/task";
import { updateResultMessage } from "../../src/ui/update-block-message";
import { task } from "./fixture";
import { mount, readySettings } from "./setup-fixture";

HTMLDialogElement.prototype.showModal = function () {
  this.open = true;
};
HTMLDialogElement.prototype.close = function () {
  this.open = false;
};

const words = () => {
  const walker = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT);
  const found: string[] = [];
  while (walker.nextNode()) {
    const node = walker.currentNode;
    const text = node.textContent?.trim();
    if (text && !node.parentElement?.closest("[hidden]")) found.push(text);
  }
  return found;
};
async function newText(press: () => Promise<void>) {
  const before = words();
  await press();
  await act(async () => new Promise((done) => setTimeout(done, 0)));
  return words()
    .filter((text) => {
      const at = before.indexOf(text);
      if (at < 0) return true;
      before.splice(at, 1);
      return false;
    })
    .join(" ");
}
const asksToRepeat = /try(ing)? (it )?again|Check for updates again|retry/iu;
type Holes = Record<string, string[]>;
const note = (holes: Holes, key: string, code: string) =>
  (holes[key] ??= []).push(code);

const chat = {
  ...task(),
  lifecycle: "running",
  agent: {
    phase: "completed",
    workspaceId: "22222222-2222-4222-8222-222222222222",
    parentDelivery: "acknowledged",
    workspaceEnforcement: "verified",
    resultAvailable: false,
  },
} as ProductTask;
const taskCodes = ProductTaskCommandResultSchema.options[1].shape.error.options;
const taskPresses = [
  "Rename",
  "Pin",
  "Cancel work",
  "Close chat",
  "Run Agent",
  "Observe same Agent",
];

async function taskSheet() {
  const h = await mount({
    shell: true,
    value: readySettings(true),
    signIn: "authenticated",
  });
  await act(async () => h.f.emit("tasks", { revision: 1, tasks: [chat] }));
  await act(async () => h.c.navigate({ area: "chatgpt", taskId: chat.taskId }));
  await act(async () => h.c.overlay("task"));
  const objective =
    document.querySelector<HTMLTextAreaElement>("#agent-objective")!;
  await act(async () => {
    Object.getOwnPropertyDescriptor(
      HTMLTextAreaElement.prototype,
      "value",
    )!.set!.call(objective, "Read the project");
    objective.dispatchEvent(new Event("input", { bubbles: true }));
  });
  return h;
}

describe("a refused task command", () => {
  it("is said by the chat's sheet", { timeout: 600_000 }, async () => {
    const holes: Holes = {};
    for (const label of taskPresses)
      for (const code of taskCodes) {
        const h = await taskSheet();
        vi.mocked(h.f.api.task).mockResolvedValue({
          ok: false,
          error: code,
          state: { revision: 1, tasks: [chat] },
        });
        const said = await newText(() => h.click(label));
        const intention = label === "Cancel work" ? "cancel:x" : "rename:x";
        const result = taskFailure(code, intention);
        const sentence = taskActionFeedback("x", result).slice(3);
        if (!said) note(holes, `silent | ${label}`, code);
        else if (!said.includes(sentence))
          note(holes, `general | ${label}`, code);
        if (result.state === "unknown" && asksToRepeat.test(said))
          note(holes, `advice | ${label}`, code);
        expect(said).not.toContain("result above");
        await h.dispose();
      }
    expect(holes).toEqual({});
  });
});

const updateCodes = mappedOperationCodes.filter(
  (code) =>
    code.startsWith("UPDATE_") &&
    ["refused", "failed", "unknown"].includes(mappedOperationOutcome(code)!),
);
const available = {
  phase: "available",
  version: "0.1.9",
  deferred: false,
} as const;
const ready = {
  phase: "ready",
  version: "0.1.9",
  deferred: false,
  blockedBy: null,
} as const;
const updatePresses = [
  ["settings/general", null, "Check for updates"],
  ["update sheet", available, "Download Update"],
  ["update sheet", available, "Skip This Version"],
  ["update sheet", available, "Remind Me Later"],
  ["update sheet", ready, "Remind Me Later"],
  ["update sheet", ready, "Install and Relaunch"],
] as const;

describe("a refused update command", () => {
  it(
    "says the reason its code has where it was pressed",
    { timeout: 600_000 },
    async () => {
      const general = updateResultMessage("failed", false, "UPDATE_NO_SUCH");
      const holes: Holes = {};
      expect(updateCodes.length).toBeGreaterThan(0);
      for (const [place, view, label] of updatePresses)
        for (const code of updateCodes) {
          const h = await mount({
            shell: true,
            value: readySettings(true),
            page: "general",
          });
          if (view) {
            await act(async () => h.f.emit("update", view));
            await act(async () => h.c.overlay("update"));
          }
          vi.mocked(h.f.api.installedUpdate).mockResolvedValue({
            phase: "failed",
            code,
            recoveryRequired: false,
          });
          const said = await newText(() => h.click(label));
          const unresolved = updateOutcomeUnresolved(code);
          const sentence = updateResultMessage("failed", false, code);
          const key = `${place} | ${label}`;
          if (!said) note(holes, `silent | ${key}`, code);
          else if (
            !unresolved &&
            sentence !== general &&
            !words().join(" ").includes(sentence)
          )
            note(holes, `general | ${key}`, code);
          if (unresolved && asksToRepeat.test(said))
            note(holes, `advice | ${key}`, code);
          await h.dispose();
        }
      expect(holes).toEqual({});
    },
  );
});

describe("a refused read of earlier local tests", () => {
  it.each(SelfTestResponseSchema.options[0].shape.code.options)(
    "is said: %s",
    async (code) => {
      const h = await mount({ shell: true, value: readySettings(true) });
      Object.assign(h.f.api, {
        selfTest: vi.fn(async () => ({ ok: false, code })),
      });
      await act(async () => h.c.navigate({ area: "chatgpt" }));
      await act(async () => h.c.overlay("deep-test"));
      expect(await newText(() => h.click("Previous local results"))).toBe(
        "Previous test results are unavailable. No test was repeated.",
      );
    },
  );
});
