import type { ProductTasksState } from "../../ipc/task/task";
import type { RegistryAnswer, TaskRegistryClient } from "./owner";

type Answer = RegistryAnswer<ProductTasksState>;

// Recovery belongs to the engine, even when it gave this run no tasks.
export function createRecovery(
  registry: () => TaskRegistryClient | null,
  doubt: (client: TaskRegistryClient) => void,
) {
  let recovering: TaskRegistryClient | null = null;
  let ended: Promise<void> = Promise.resolve();

  function start(go: TaskRegistryClient, send: () => Promise<Answer>) {
    recovering = go;
    const answered = send();
    ended = answered.then(async (answer) => {
      const status =
        answer.status === "unknown" && answer.later
          ? await answer.later
          : answer.status;
      // A replacement engine has already read what this one left.
      if (recovering !== go || registry() !== go) return;
      recovering = null;
      if (status === "unknown") doubt(go);
    });
    return answered;
  }

  return {
    start,
    get underWay() {
      return recovering !== null && recovering === registry();
    },
    get ended() {
      return ended;
    },
  };
}
