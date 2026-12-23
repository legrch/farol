// Runs the TypeScript context store from its source for the Go test: one call
// per line in, one answer per line out.
import { registerHooks } from "node:module";

// The product bundles these sources, so their relative imports name no file.
registerHooks({
  resolve(specifier, context, next) {
    if (specifier.startsWith(".") && !/\.[cm]?[jt]s$/u.test(specifier)) {
      try {
        return next(`${specifier}.ts`, context);
      } catch {
        // Not a TypeScript source: resolve it as written.
      }
    }
    return next(specifier, context);
  },
});

const { PrivateContextStore } =
  await import("../../../src/modules/chat/infra/repo/context.ts");
const store = new PrivateContextStore({ root: process.argv[2] });
// A line ends at a newline alone: the calls hold U+2028 as it is, which
// readline would also break at.
async function* lines(input) {
  let rest = "";
  for await (const chunk of input.setEncoding("utf8")) {
    const [first, ...others] = chunk.split("\n");
    rest += first;
    for (const other of others) {
      yield rest;
      rest = other;
    }
  }
}

for await (const line of lines(process.stdin)) {
  const [method, ...parameters] = JSON.parse(line);
  let answer;
  try {
    answer = { ok: (await store[method](...parameters)) ?? null };
  } catch (error) {
    answer = { error: error.message };
  }
  process.stdout.write(`${JSON.stringify(answer)}\n`);
}
