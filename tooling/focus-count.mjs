// A Vitest reporter for tooling/focus-vitest.mjs: it writes how many cases of
// the run were executed to the file that FOCUS_VITEST_COUNT names. It prints
// nothing.
import { writeFileSync } from "node:fs";

export default class FocusCount {
  onTestRunEnd(modules) {
    let executed = 0;
    for (const module of modules)
      for (const test of module.children.allTests())
        if (["passed", "failed"].includes(test.result().state)) executed++;
    writeFileSync(process.env.FOCUS_VITEST_COUNT, String(executed));
  }
}
