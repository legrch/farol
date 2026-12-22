import {
  createLocalTaskOwner,
  type LocalTaskOwnerPorts,
} from "../../apps/desktop/task/local";
import type { TaskOwner } from "../../apps/desktop/task/owner";
import type { PrivateLiveTaskStore } from "../../apps/desktop/task/store";
import {
  createTurnTable,
  type SettledLifecycle,
} from "../../apps/desktop/task/turns";
import { LiveTaskRegistry } from "../../src/apps/desktop/live-task-registry";

// The local task owner over a registry a test seeds, with a scripted save in
// place of the live-task file. Nothing is read from disk: `open` answers what
// the test put in the registry.

export function scriptedStore(
  save: (state: unknown) => Promise<void> = async () => undefined,
): PrivateLiveTaskStore {
  return {
    save,
    load: async () => null,
  } as unknown as PrivateLiveTaskStore;
}

export function localOwner(
  options: Readonly<{
    registry?: LiveTaskRegistry;
    save?: (state: unknown) => Promise<void>;
    ports?: Partial<LocalTaskOwnerPorts>;
  }> = {},
) {
  const registry = options.registry ?? new LiveTaskRegistry(5);
  let store: PrivateLiveTaskStore | null = scriptedStore(options.save);
  let chain = Promise.resolve();
  let restored = true;
  const owner = createLocalTaskOwner(
    {
      liveTaskStore: () => store,
      setLiveTaskStore: (value) => {
        store = value;
      },
      liveTaskPersistence: () => chain,
      setLiveTaskPersistence: (value) => {
        chain = value;
      },
      liveTaskRegistryRestored: () => restored,
      setLiveTaskRegistryRestored: (value) => {
        restored = value;
      },
      setSelectedTaskId: () => undefined,
      chatGptHomeUrl: () => "https://chatgpt.com/",
      liveTaskRoutes: new Map(),
      createLiveChatGptRoute: () => ({ dispose: () => undefined }),
      statePaths: () => ({ liveTasks: "/unused" }),
      openStore: () => store!,
      publishTasksState: () => undefined,
      agentStartRolledBack: async () => undefined,
      env: {},
      ...options.ports,
    },
    registry,
  );
  return { owner, registry };
}

// The turn part of an owner over a real turn table and nothing else: a test of
// the turn lifecycle sees what a turn's end writes and which turns are in
// flight.
export function turnOwner(
  ports: Readonly<{
    apply: (taskId: string, value: SettledLifecycle) => void;
    inFlight?: (taskId: string, value: boolean) => void;
  }>,
) {
  const table = createTurnTable();
  const answer = async () => ({ status: "done", value: {} }) as never;
  const owner: Pick<TaskOwner, "ref" | "launch" | "settle"> = {
    ref: (taskId) => ({ taskId, turnId: "turn" }),
    launch: ({ taskId }, epoch) => {
      table.open(taskId, epoch);
      ports.inFlight?.(taskId, true);
      return answer();
    },
    settle: ({ taskId }, epoch, result) => {
      ports.inFlight?.(taskId, false);
      const written = table.settle(taskId, epoch, result);
      if (written) ports.apply(taskId, written);
      return answer();
    },
  };
  return { owner, table };
}
