import {
  activityProbeSchema,
  appBindingSchema,
  preparedTaskSchema,
} from "../../../../apps/desktop/chat/probe";
import type { InstantProfileRefusal } from "../../../../apps/desktop/chat/instant";
import {
  appBindingRefusal,
  initialReadinessRefusal,
  instantProfileFailureCode,
  preparedTaskDecision,
  readinessRefusal,
  remainingMs,
  type PreparedSnapshot,
} from "../../../../apps/desktop/chat/task";
import type { Turn } from "./begin";
import { monotonicNow } from "./clock";
import type { ChatGptReadonlyTaskResult } from "./result";
import {
  activityProbe,
  bindChatGptAppScript,
  prepareTaskScript,
} from "./scripts";
import type { ChatGptRouteSurface } from "./surface";
import { uploadChatGptAttachments } from "./upload";

// From the opened page to a filled composer. Every step either refuses, and
// then nothing was sent, or leaves the page ready for the next one.

type Refusal = ChatGptReadonlyTaskResult;
type Refused = Readonly<{ refused: Refusal }>;

// The exact page a turn is bound to, from its validation to its Send.
export type TurnTarget = Readonly<{
  candidate: ChatGptRouteSurface;
  // The address that was validated.
  url: string;
  // The page the next script is addressed to. Ping addresses whatever page is
  // current; every other turn addresses the validated identity.
  href: () => string;
  // Why nothing may act on the page any more, or null. Read live, and called
  // with nothing awaited between it and the effect it guards.
  refusal: () => Refusal | null;
}>;

export type PreparedTurn = Readonly<{
  target: TurnTarget;
  task: PreparedSnapshot;
}>;

export async function prepareTurn(turn: Turn): Promise<PreparedTurn | Refused> {
  const opened = await openPage(turn);
  if ("refused" in opened) return opened;
  const { candidate } = opened;
  if (turn.instant) {
    const refused = await prepareProfile(turn, candidate);
    if (refused) return { refused };
  }
  turn.timing("profile_ready");
  if (turn.instant) {
    // Profile preparation may navigate. Its composer/model probes are not
    // authentication evidence for the new document's dispatch.
    const { state } = await turn.observeReadiness();
    if (state !== "authenticated")
      return { refused: turn.seen.notReady(readinessRefusal(state)) };
  }
  const target = bindTarget(turn, candidate);
  // Ping types and sends regardless of what the page is doing.
  if (!turn.ping) {
    const running = await refuseRunningPage(turn, candidate);
    if (running) return { refused: running };
  }
  const beforeBinding = target.refusal();
  if (beforeBinding) return { refused: beforeBinding };
  if (turn.requiredAppName !== undefined) {
    const unbound = await bindApp(turn, target, turn.requiredAppName);
    if (unbound) return { refused: unbound };
  }
  const beforePrompt = target.refusal();
  if (beforePrompt) return { refused: beforePrompt };
  const filled = await fillComposer(turn, target);
  if ("refused" in filled) return filled;
  if (turn.call.attachments.length > 0) {
    const beforeUpload = target.refusal();
    if (beforeUpload) return { refused: beforeUpload };
    const failed = await attachFiles(turn, candidate);
    if (failed) return { refused: failed };
  }
  return { target, task: filled.task };
}

async function openPage(
  turn: Turn,
): Promise<Readonly<{ candidate: ChatGptRouteSurface }> | Refused> {
  const { route, seen } = turn;
  const opened = await route.open();
  turn.throwIfCancelled();
  if (opened.status !== "opened")
    return { refused: seen.refused("CHATGPT_PAGE_UNREACHABLE") };
  const readiness = await turn.observeReadiness();
  turn.throwIfCancelled();
  const unready = initialReadinessRefusal(readiness);
  if (unready !== null) return { refused: seen.notReady(unready) };
  const candidate = route.surface();
  if (!candidate || candidate.isDestroyed())
    return { refused: seen.refused("CHATGPT_COMPOSER_UNAVAILABLE") };
  // A Cancel that ended this turn while it waited must not reach the page.
  turn.throwIfCancelled();
  // The page learns which turn this is before the turn's first effect on it.
  route.markTurn(candidate.webContents, turn.active.epoch);
  return { candidate };
}

async function prepareProfile(
  turn: Turn,
  candidate: ChatGptRouteSurface,
): Promise<Refusal | null> {
  const { route, seen, deadline, generation } = turn;
  const { observer, profile } = turn.call;
  let failure: InstantProfileRefusal | null;
  if (turn.ping) {
    // The explicit connection check never refuses for a profile step.
    const prepared = await route.prepareCheckProfile(
      candidate,
      deadline,
      generation,
    );
    try {
      observer.onProfileSteps?.(prepared.steps);
    } catch {
      // Reporting cannot change what is sent.
    }
    failure = prepared.refusal;
  } else {
    const activity = await turn
      .execute(candidate.webContents, activityProbe)
      .then((answer) => activityProbeSchema.safeParse(answer))
      .catch(() => activityProbeSchema.safeParse(null));
    if (!activity.success || activity.data.running)
      return seen.refused("CHATGPT_TASK_IN_PROGRESS");
    failure = await route.prepareInstantProfile(
      candidate,
      profile === "temporary-instant",
      deadline,
      generation,
    );
  }
  return failure === null
    ? null
    : seen.refused(instantProfileFailureCode(profile, failure));
}

// The page identity the readiness read just validated, taken once. Every
// remaining step before the click that actually submits (the activity read,
// typing the prompt, an attachment upload, and each retry of the click itself)
// re-checks this exact identity first: a navigation in between must never let a
// later step act on a conversation nobody validated. Once the click is
// acknowledged, the page is already committed and following the answer owns
// tracking it from there.
function bindTarget(turn: Turn, candidate: ChatGptRouteSurface): TurnTarget {
  const { route, seen } = turn;
  const url = candidate.webContents.getURL();
  // Preparing the profile may have replaced the document.
  turn.throwIfCancelled();
  route.markTurn(candidate.webContents, turn.active.epoch);
  const documentGeneration = route.documentGeneration();

  const identityLost = (): boolean => {
    const active = route.surface();
    if (turn.ping) return !active || active.isDestroyed();
    return (
      !active ||
      active !== candidate ||
      active.isDestroyed() ||
      turn.superseded() ||
      documentGeneration !== route.documentGeneration() ||
      active.webContents.getURL() !== url
    );
  };
  const unready = (): Refusal | null => {
    if (turn.ping) return null;
    const latest = route.readiness.latest();
    if (identityLost()) return null;
    const current =
      latest &&
      latest.surface === candidate &&
      latest.documentGeneration === documentGeneration &&
      latest.url === url
        ? latest
        : null;
    if (
      current?.observation.state === "authenticated" &&
      current.sequence === route.readiness.sequence()
    )
      return null;
    return seen.notReady(readinessRefusal(current?.observation.state));
  };
  return {
    candidate,
    url,
    href: () => (turn.ping ? candidate.webContents.getURL() : url),
    refusal: () =>
      unready() ??
      (identityLost()
        ? seen.refused("CHATGPT_TASK_NAVIGATED_BEFORE_SUBMIT")
        : null),
  };
}

async function refuseRunningPage(
  turn: Turn,
  candidate: ChatGptRouteSurface,
): Promise<Refusal | null> {
  let answer: unknown;
  try {
    answer = await turn.execute(candidate.webContents, activityProbe);
  } catch {
    return turn.seen.refused("CHATGPT_UI_UNRECOGNIZED");
  }
  const activity = activityProbeSchema.safeParse(answer);
  if (!activity.success) return turn.seen.refused("CHATGPT_UI_UNRECOGNIZED");
  turn.route.recordActivity(activity.data.running);
  return activity.data.running
    ? turn.seen.refused("CHATGPT_TASK_IN_PROGRESS")
    : null;
}

async function bindApp(
  turn: Turn,
  target: TurnTarget,
  appName: string,
): Promise<Refusal | null> {
  let answer: unknown;
  try {
    answer = await turn.execute(
      target.candidate.webContents,
      bindChatGptAppScript(
        appName,
        target.href(),
        turn.call.observer.manualDeepTest === true,
      ),
    );
  } catch {
    return turn.seen.refused("CHATGPT_UI_UNRECOGNIZED");
  }
  const binding = appBindingSchema.safeParse(answer);
  if (!binding.success) return turn.seen.refused("CHATGPT_UI_UNRECOGNIZED");
  const refusal = appBindingRefusal(binding.data);
  return refusal === null ? null : turn.seen.refused(refusal);
}

async function fillComposer(
  turn: Turn,
  target: TurnTarget,
): Promise<Readonly<{ task: PreparedSnapshot }> | Refused> {
  const { seen } = turn;
  const { observer, prompt } = turn.call;
  // The page has no access to this clock: it gets the instant (counting any
  // wait before it runs) and the same time left as a budget on its own
  // monotonic clock (holding across a backward wall-clock step), and refuses at
  // whichever comes first.
  const bounds = (left: number) => ({
    deadlineAt: Date.now() + left,
    budgetMs: left,
  });
  const prepared = preparedTaskSchema.safeParse(
    await turn.execute(
      target.candidate.webContents,
      prepareTaskScript(
        prompt,
        target.href(),
        turn.requiredAppName,
        bounds(remainingMs(turn.deadline, monotonicNow())),
        observer.manualDeepTest === true || observer.connectionCheck === true,
        observer.connectionCheck === true,
      ),
    ),
  );
  if (!prepared.success)
    return { refused: seen.refusedWithoutText("CHATGPT_COMPOSER_UNAVAILABLE") };
  // The page compared its own location against the validated identity before
  // touching the composer. Where it found another page, nothing was typed.
  const decision = preparedTaskDecision(prepared.data, {
    requiresComposerText: Boolean(
      observer.manualDeepTest || observer.connectionCheck,
    ),
  });
  if (decision.kind === "refused")
    return { refused: seen.refused(decision.code) };
  if (decision.kind === "unavailable")
    return { refused: seen.refusedWithoutText("CHATGPT_COMPOSER_UNAVAILABLE") };
  return { task: decision.task };
}

async function attachFiles(
  turn: Turn,
  candidate: ChatGptRouteSurface,
): Promise<Refusal | null> {
  const uploaded = await uploadChatGptAttachments(
    candidate.webContents,
    turn.call.attachments,
    // Checked right before every effect the upload has on the page.
    { cancelled: turn.superseded },
  );
  return uploaded.status === "failed" ? turn.seen.refused(uploaded.code) : null;
}
