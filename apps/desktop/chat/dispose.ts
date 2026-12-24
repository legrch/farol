/**
 * Destroys the pages of an engine that is gone. One that cannot be destroyed
 * leaves none of the others open; the first failure is thrown after the last.
 */
export function disposeEach(
  pages: readonly Readonly<{ dispose(): void }>[],
): void {
  const failures: unknown[] = [];
  for (const page of pages) {
    try {
      page.dispose();
    } catch (error) {
      failures.push(error);
    }
  }
  if (failures.length > 0) throw failures[0];
}
