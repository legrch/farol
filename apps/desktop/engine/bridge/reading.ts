// What an engine writes on its diagnostic stream while its start reads what it
// retains: a count that grows, and nothing about what was read. Whatever else is
// there is left alone, and an engine that writes no such line is waited for as
// long as before.

const line = /^farol-reading ([0-9]{1,15})$/u;
// Longer than any such line, so that a longer one never passes for it.
const longest = 40;

/** Calls moved for each line whose count is above every count before it. */
export function watchReading(moved: () => void): (data: Buffer) => void {
  let rest = "";
  let read = 0;
  return (data) => {
    const lines = (rest + data.toString("latin1")).split("\n");
    rest = lines.pop()!.slice(0, longest);
    for (const each of lines) {
      const count = Number(line.exec(each)?.[1] ?? 0);
      if (count <= read) continue;
      read = count;
      moved();
    }
  };
}
