// The size limit of a context summary's prompt, in characters. It is a fixed
// rule, overridden only by a valid whole number. What a handoff and its
// checkpoint may hold is Go's to say.

export const DEFAULT_MAXIMUM_PROMPT_CHARACTERS = 128 * 1_024;

export function promptBudgetValid(budget: number): boolean {
  return Number.isSafeInteger(budget) && budget >= 1;
}

export function promptWithinBudget(prompt: string, budget: number): boolean {
  return prompt.length <= budget;
}
