import type { z } from "zod";
import {
  boundedProbe,
  type BoundedProbe,
} from "../../../../apps/desktop/chat/bounded";
import { taskProbeSchema } from "../../../../apps/desktop/chat/probe";
import {
  DEFAULT_TASK_POLL_MS,
  appendAnswerItem,
  assistantCorrelation,
  conversationCreatedBySubmission,
  nextStablePolls,
  pageLostAcrossAwait,
  pinnedConversationAfter,
  submittedProbeFailureCode,
  textGrowth,
  textTurnCompleted,
  userCorrelation,
  type PreparedSnapshot,
} from "../../../../apps/desktop/chat/task";
import { atDeadline } from "../../../pkg/deadline/deadline";
import type { Turn } from "./begin";
import { monotonicClock, monotonicNow } from "./clock";
import {
  allowedChatGptPageUrl,
  canonicalChatGptConversationUrl,
} from "./policy";
import type { PreparedTurn } from "./prepare";
import { observationLost, waitForReceipt } from "./receipt";
import type { ChatGptConnectorCheckResult } from "./result";
import { taskProbeScript } from "./scripts";
import type { ChatGptRouteSurface } from "./surface";
import { ChatGptPublicTurn } from "./turn";

// After the Send: the page is read, again and again, until the answer stands
// still, the receipt arrives, or nobody can tell any more. Nothing here sends.

type Probe = z.infer<typeof taskProbeSchema>;

/** Follows a submitted turn to its end. Every failure here is "unknown". */
export async function followTurn(
  turn: Turn,
  { target, task }: PreparedTurn,
): Promise<ChatGptConnectorCheckResult> {
  const { route, seen } = turn;
  const { observer, appTarget } = turn.call;
  const semanticOutput =
    route.options.publicOutputProfile === "message-anchors-v1";
  const pollMs = route.options.taskPollMs ?? DEFAULT_TASK_POLL_MS;
  const address = followAddress(target.url, route.options.e2eOrigin);
  let publicTurn: ChatGptPublicTurn | null = null;
  let stablePolls = 0;
  let outstanding: Promise<BoundedProbe<unknown>> | null = null;

  while (monotonicNow() < turn.deadline) {
    turn.throwIfCancelled();
    const page = route.surface();
    if (
      !page ||
      page !== target.candidate ||
      page.isDestroyed() ||
      !address.arrive(page.webContents.getURL())
    )
      return seen.unknown("CHATGPT_TASK_PAGE_LOST");

    if (
      turn.instant &&
      appTarget !== undefined &&
      observer.readConnectorReceipt
    ) {
      const receipt = await waitForReceipt(turn, page, () =>
        observer.readConnectorReceipt!(),
      );
      if (receipt === null || monotonicNow() >= turn.deadline) break;
      if (
        receipt === "invalidated" ||
        observationLost(turn, page) ||
        !address.remain(page.webContents.getURL())
      )
        return seen.unknown("CHATGPT_TASK_PAGE_LOST");
      if (receipt === true) {
        turn.timing("receipt_confirmed");
        return seen.receiptConfirmed();
      }
    }

    // A probe that stalls, or fails at or after the observation deadline, is a
    // timeout whatever the page script did: the submission's outcome stays
    // unknown and Send is never replayed. A failure before the deadline keeps
    // its own classification.
    let probed: BoundedProbe<unknown>;
    if (appTarget !== undefined && observer.readConnectorReceipt) {
      // A stuck, read-only page probe must not hide a subsequently arrived
      // connector receipt. Keep only one outstanding probe and never retry the
      // effectful Send.
      outstanding ??= readPage(turn, page, task, semanticOutput);
      const answered = await withinOnePoll(turn, outstanding, pollMs);
      if (answered === stillPending) continue;
      outstanding = null;
      probed = answered;
    } else {
      probed = await readPage(turn, page, task, semanticOutput);
    }
    // The closing return reports the timeout as unknown.
    if (probed.status === "timeout") break;
    const parsed = taskProbeSchema.safeParse(probed.value);
    if (!address.remain(page.webContents.getURL()))
      return seen.unknown("CHATGPT_TASK_PAGE_LOST");
    if (!parsed.success) return seen.unknown("CHATGPT_TASK_ERROR");
    const probe = parsed.data;
    const failure = submittedProbeFailureCode(probe);
    if (failure !== null) return seen.unknown(failure);
    if (!(await correlate(turn, probe)))
      return seen.unknown("CHATGPT_TASK_OUTPUT_CHANGED");
    const { userId, assistantId } = seen;
    const correlated =
      userId !== null &&
      assistantId !== null &&
      probe.turnUserId === userId &&
      probe.turnAssistantId === assistantId;
    turn.throwIfCancelled();

    if (semanticOutput && correlated) {
      publicTurn ??= new ChatGptPublicTurn(userId, assistantId);
      const next = publicTurn.observe(probe.publicFrame, performance.now());
      await showItems(turn, next);
      turn.throwIfCancelled();
      if (next.completed) return seen.completed(address.conversation());
      await route.pollDelay(pollMs);
      continue;
    }

    const growth = correlated
      ? textGrowth(seen.observedText, probe.assistantText)
      : "unchanged";
    if (growth === "diverged")
      return seen.unknownWithoutTurn("CHATGPT_TASK_OUTPUT_CHANGED");
    if (growth === "grew") await showGrowth(turn, probe.assistantText);
    const facts = {
      correlated,
      observedCharacters: seen.observedCharacters,
      sendVisible: probe.sendVisible,
    };
    stablePolls =
      growth === "regressed"
        ? 0
        : nextStablePolls({
            ...facts,
            grew: growth === "grew",
            busy: probe.busy,
            stablePolls,
          });
    if (textTurnCompleted({ ...facts, accepted: userId !== null, stablePolls }))
      return seen.completed(address.conversation());
    await route.pollDelay(pollMs);
  }
  return seen.unknown("CHATGPT_TASK_TIMEOUT");
}

// The conversation a submission belongs to, once the page shows one. A
// submission made from the home page is allowed exactly one transition, to the
// conversation it creates; after that, another conversation -- or the home page
// again -- is a page this submission does not own, however much its messages
// resemble the prompt.
function followAddress(startUrl: string, e2eOrigin: string | null) {
  const canonical = (url: string) =>
    canonicalChatGptConversationUrl(url, e2eOrigin);
  let pinned = canonical(startUrl);
  let current = startUrl;
  return {
    // A new poll finds the page here. Says whether it still is the turn's.
    arrive(url: string): boolean {
      if (!allowedChatGptPageUrl(url, e2eOrigin)) return false;
      const pinning = pinnedConversationAfter(pinned, canonical(url));
      if (pinning.lost) return false;
      pinned = pinning.pinned;
      current = url;
      return true;
    },
    // The page is here after an await within the poll.
    remain(url: string): boolean {
      const conversation = canonical(url);
      const created = conversationCreatedBySubmission(
        pinned,
        conversation,
        allowedChatGptPageUrl(url, e2eOrigin),
      );
      if (pageLostAcrossAwait(current, url, created)) return false;
      if (created) pinned = conversation;
      current = url;
      return true;
    },
    conversation: () => canonical(current),
  };
}

function readPage(
  turn: Turn,
  page: ChatGptRouteSurface,
  task: PreparedSnapshot,
  semantic: boolean,
): Promise<BoundedProbe<unknown>> {
  const { userId, assistantId } = turn.seen;
  return boundedProbe(
    monotonicClock,
    () =>
      turn.execute(
        page.webContents,
        taskProbeScript(
          turn.call.prompt,
          task.baselineMessageIds,
          { semantic, userId, assistantId },
          turn.requiredAppName,
        ),
        "response",
      ),
    turn.deadline,
  );
}

const stillPending = Symbol("probe pending");

// The probe's answer, if it comes within one poll. The probe itself goes on.
function withinOnePoll(
  turn: Turn,
  probe: Promise<BoundedProbe<unknown>>,
  pollMs: number,
): Promise<BoundedProbe<unknown> | typeof stillPending> {
  let cancelWait: (() => void) | undefined;
  return Promise.race([
    probe,
    new Promise<typeof stillPending>((resolve) => {
      cancelWait = atDeadline(
        Math.min(turn.deadline, monotonicNow() + pollMs),
        monotonicClock,
        () => resolve(stillPending),
      );
    }),
  ]).finally(() => {
    cancelWait?.();
  });
}

// Adopts the IDs of this turn's messages the first time the page shows them.
// False: a message it had adopted is another one now.
async function correlate(turn: Turn, probe: Probe): Promise<boolean> {
  const { seen } = turn;
  const { observer } = turn.call;
  const user = userCorrelation(probe.turnUserId, seen.userId);
  if (user.kind === "changed") return false;
  if (user.kind === "adopt") {
    seen.userId = user.id;
    await observer.onCorrelation?.({
      turnUserId: user.id,
      turnAssistantId: seen.assistantId,
    });
  }
  const assistant = assistantCorrelation(
    probe.turnUserId,
    probe.turnAssistantId,
    seen.userId,
    seen.assistantId,
  );
  if (assistant.kind === "changed") return false;
  if (assistant.kind === "adopt") {
    seen.assistantId = assistant.id;
    await observer.onCorrelation?.({
      turnUserId: assistant.userId,
      turnAssistantId: assistant.id,
    });
  }
  return true;
}

// Tells the new items one by one, each only while the turn is still followed.
async function showItems(
  turn: Turn,
  next: ReturnType<ChatGptPublicTurn["observe"]>,
): Promise<void> {
  const { seen } = turn;
  for (const item of next.items) {
    turn.throwIfCancelled();
    await turn.call.observer.onVisibleItem?.(item);
    seen.deltaCount += 1;
    if (item.channel === "answer") {
      seen.observedText = appendAnswerItem(seen.observedText, item.text);
      seen.observedCharacters = seen.observedText.length;
    }
  }
  if (seen.observedText !== next.answer)
    throw new Error("CHATGPT_TASK_OUTPUT_CHANGED");
}

async function showGrowth(turn: Turn, text: string): Promise<void> {
  const { seen } = turn;
  const delta = text.slice(seen.observedText.length);
  seen.observedText = text;
  seen.observedCharacters = text.length;
  // Without semantic items every delta is one of text, so the count numbers it.
  seen.deltaCount += 1;
  await turn.call.observer.onTextDelta?.({
    sequence: seen.deltaCount,
    delta,
    text,
    observedCharacters: text.length,
  });
}
