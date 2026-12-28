// The record's phases and the steps' states, as the owner reads them. An
// operation's ID and a step's code tell them nothing.
import type { Earlier } from "./read";

type Observation = Extract<Earlier, { kind: "result" }>["observation"];

export const ends: Readonly<Record<string, string>> = {
  prepared: "did not finish.",
  completed: "finished.",
  failed: "failed.",
  outcome_unknown: "could not confirm how it ended.",
};
const stepEnds = {
  pass: "passed.",
  fail: "failed.",
  unknown: "could not be confirmed.",
  not_tested: "not tested.",
} as const;

export const unavailable =
  "Previous test results are unavailable. No test was repeated.";

export const stepSentences = (observation: Observation): string[] =>
  observation.report?.steps.map(
    (step) =>
      `${step.name.charAt(0).toUpperCase()}${step.name.slice(1)}: ${stepEnds[step.status]}`,
  ) ?? [];

/** `number` is the test's place in the shown record. */
export function resultSentence(
  number: number,
  observation: Observation,
): string {
  const test = `Test ${number}`;
  return !observation.report
    ? `${test} has no recorded result.`
    : observation.state === "observed"
      ? `${test}, step by step.`
      : `${test}: Farol could not confirm the whole result. These steps are recorded.`;
}

export const recordSentence = (count: number): string =>
  count ? "Previous local tests" : "No previous local tests found.";
