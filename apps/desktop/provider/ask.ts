// One question to the turn owner. A rejection or a missed deadline is a lost
// answer: the caller learns nothing from it, neither yes nor no, and does not
// ask again.

export const ANSWER_MS = 30_000;

export type Answer<T> =
  Readonly<{ lost: false; value: T }> | Readonly<{ lost: true }>;

export function ask<T>(
  question: Promise<T>,
  deadlineMs: number = ANSWER_MS,
): Promise<Answer<T>> {
  return new Promise((resolve) => {
    const deadline = setTimeout(() => resolve({ lost: true }), deadlineMs);
    deadline.unref?.();
    question.then(
      (value) => {
        clearTimeout(deadline);
        resolve({ lost: false, value });
      },
      () => {
        clearTimeout(deadline);
        resolve({ lost: true });
      },
    );
  });
}
