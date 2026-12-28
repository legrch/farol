import type { RendererFacade } from "../../contract/facade";
import type { WindowSnapshot } from "../../contract/snapshot";
import { Icon } from "../../kit/icon";
import { activateTask } from "./activate";

/** Farol's own tasks, listed with the conversations of the ChatGPT page. */
export function FarolWork({
  snapshot,
  facade,
}: Readonly<{ snapshot: WindowSnapshot; facade: RendererFacade }>) {
  const { destination } = snapshot;
  const tasks = snapshot.tasks.tasks.filter((task) => task.agent);
  if (destination.area !== "chatgpt" || !tasks.length) return null;
  return (
    <nav className="chat-work-list" aria-label="Farol work">
      <h2>Farol work</h2>
      {tasks.map((task) => (
        <button
          key={task.taskId}
          aria-current={destination.taskId === task.taskId ? "page" : undefined}
          onClick={() => activateTask(facade, task)}
        >
          <Icon name="chatgpt" />
          <span>
            {task.label}
            <small>{task.agent?.phase.replaceAll("_", " ")}</small>
          </span>
        </button>
      ))}
    </nav>
  );
}
