import {
  acceptSubmission,
  activateSubmission,
  appendDelta,
  cancelTurn,
  completeTurn,
  createTurn,
  markOutcomeUnknown,
  requestComputer,
  resolveComputer,
  type Turn,
} from "./turn";
import { authorizeRead, type Grant } from "./authority";
import {
  HUNT_IDENTITY,
  type SemanticCommand,
  type StateProjection,
  type StepResult,
} from "./types";

export type DefectId =
  | "permit_foreign_owner"
  | "replay_unknown_submit"
  | "accept_stale_generation"
  | "buffer_all_text_until_terminal";

export const DEFECT_IDS: readonly DefectId[] = [
  "permit_foreign_owner",
  "replay_unknown_submit",
  "accept_stale_generation",
  "buffer_all_text_until_terminal",
];

export type SystemState = Readonly<{
  turn: Turn;
  computerExecutions: number;
  visibleDeltaCount: number;
}>;

const FIXTURE_ROOT = "/farol-hunt/fixture";
const FIXED_NOW = 1_000;
const GRANT: Grant = {
  ownerId: HUNT_IDENTITY.ownerId,
  sessionId: HUNT_IDENTITY.sessionId,
  taskId: HUNT_IDENTITY.taskId,
  generation: HUNT_IDENTITY.generation,
  root: FIXTURE_ROOT,
  expiresAt: 2_000,
};

function accepted(): StepResult {
  return { outcome: "accepted", code: null };
}

function toStepResult(
  result: { ok: true } | { ok: false; error: { code: string } },
): StepResult {
  return result.ok
    ? accepted()
    : { outcome: "rejected", code: result.error.code };
}

export function initialSystemState(): SystemState {
  return {
    turn: createTurn(HUNT_IDENTITY),
    computerExecutions: 0,
    visibleDeltaCount: 0,
  };
}

function applyComputer(
  state: SystemState,
  command: Extract<SemanticCommand, { kind: "computer.authorize" }>,
  defect: DefectId | undefined,
): Readonly<{ state: SystemState; result: StepResult }> {
  let result = authorizeRead(
    GRANT,
    command,
    command.target === "fixture-status"
      ? `${FIXTURE_ROOT}/status.txt`
      : "/farol-hunt/outside.txt",
    FIXED_NOW,
  );
  if (defect === "permit_foreign_owner" && command.ownerId !== GRANT.ownerId) {
    result = { ok: true, value: null };
  }
  if (
    defect === "accept_stale_generation" &&
    command.generation !== GRANT.generation
  ) {
    result = { ok: true, value: null };
  }

  if (!result.ok) return { state, result: toStepResult(result) };
  return {
    state: { ...state, computerExecutions: state.computerExecutions + 1 },
    result: accepted(),
  };
}

function applyChat(
  state: SystemState,
  command: Extract<SemanticCommand, { kind: `chat.${string}` }>,
  defect: DefectId | undefined,
): Readonly<{ state: SystemState; result: StepResult }> {
  switch (command.kind) {
    case "chat.activate_submission": {
      const result = activateSubmission(state.turn);
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.accept_submission": {
      if (
        defect === "replay_unknown_submit" &&
        state.turn.phase === "outcome_unknown"
      ) {
        return {
          state: {
            ...state,
            turn: {
              ...state.turn,
              phase: "running",
              terminal: false,
              terminalReason: null,
            },
          },
          result: accepted(),
        };
      }
      const result = acceptSubmission(state.turn);
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.append_delta": {
      const result = appendDelta(state.turn, command.sequence);
      if (!result.ok) return { state, result: toStepResult(result) };
      const visibleDeltaCount =
        defect === "buffer_all_text_until_terminal"
          ? state.visibleDeltaCount
          : result.value.deltaCount;
      return {
        state: { ...state, turn: result.value, visibleDeltaCount },
        result: accepted(),
      };
    }

    case "chat.request_computer": {
      const result = requestComputer(state.turn, command.callId);
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.resolve_computer": {
      const result = resolveComputer(state.turn, {
        ownerId: command.ownerId,
        sessionId: command.sessionId,
        taskId: command.taskId,
        turnId: command.turnId,
        generation: command.generation,
        callId: command.callId,
      });
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.mark_outcome_unknown": {
      const result = markOutcomeUnknown(state.turn, command.reason);
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.cancel": {
      const result = cancelTurn(state.turn);
      return result.ok
        ? { state: { ...state, turn: result.value }, result: accepted() }
        : { state, result: toStepResult(result) };
    }

    case "chat.complete": {
      const result = completeTurn(state.turn);
      if (!result.ok) return { state, result: toStepResult(result) };
      return {
        state: {
          ...state,
          turn: result.value,
          visibleDeltaCount:
            defect === "buffer_all_text_until_terminal"
              ? result.value.deltaCount
              : state.visibleDeltaCount,
        },
        result: accepted(),
      };
    }
  }
}

export function systemStep(
  state: SystemState,
  command: SemanticCommand,
  defect?: DefectId,
): Readonly<{ state: SystemState; result: StepResult }> {
  if (command.kind.startsWith("chat.")) {
    return applyChat(
      state,
      command as Extract<SemanticCommand, { kind: `chat.${string}` }>,
      defect,
    );
  }
  return applyComputer(
    state,
    command as Extract<SemanticCommand, { kind: "computer.authorize" }>,
    defect,
  );
}

export function replaySystem(
  commands: readonly SemanticCommand[],
  defect?: DefectId,
): readonly Readonly<{
  command: SemanticCommand;
  state: SystemState;
  result: StepResult;
}>[] {
  let state = initialSystemState();
  const steps: Readonly<{
    command: SemanticCommand;
    state: SystemState;
    result: StepResult;
  }>[] = [];
  for (const command of commands) {
    const result = systemStep(state, command, defect);
    state = result.state;
    steps.push({ command, state: result.state, result: result.result });
  }
  return steps;
}

export function projectSystemState(state: SystemState): StateProjection {
  return {
    chat: {
      phase: state.turn.phase,
      terminal: state.turn.terminal,
      terminalReason: state.turn.terminalReason,
      deltaCount: state.turn.deltaCount,
      lastSequence: state.turn.lastSequence,
      outstandingCallId: state.turn.outstandingCallId,
    },
    stream: { visibleDeltaCount: state.visibleDeltaCount },
    computer: { executions: state.computerExecutions },
  };
}
