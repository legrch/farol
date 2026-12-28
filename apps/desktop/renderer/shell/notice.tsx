import { useEffect, useState } from "react";
import {
  PAGE_NOTICE_ARM_MS,
  type PageNotice,
} from "../../../../src/pkg/ipc/runtime";

// A host is read from its end, so a long one loses its start.
const SHOWN_ORIGIN = 60;

const words: Readonly<Record<PageNotice["kind"], string>> = {
  "link-refused": "This link is not opened inside Farol.",
  "address-refused":
    "The page tried to open an address that Farol does not open.",
  "sign-in-failed": "The sign-in page did not open.",
  "conversation-set-aside":
    "Farol could not read the saved conversation, so it kept that file aside and starts without it.",
  "conversation-unread":
    "Farol could not restore the saved conversation, so it starts without it and tries again at the next start. Your chats are still in ChatGPT.",
};

/** One line above the ChatGPT page: what happened, and at most one step. */
export function PageNoticeBar({
  notice,
  onAnswer,
}: {
  notice: PageNotice;
  onAnswer: (action: "open" | "again" | "dismiss", id: number) => void;
}) {
  const step =
    notice.kind === "link-refused" && notice.origin !== undefined
      ? (["open", "Open in browser"] as const)
      : notice.kind === "sign-in-failed"
        ? (["again", "Try again"] as const)
        : null;
  const [armed, setArmed] = useState<number | null>(null);
  useEffect(() => {
    const timer = setTimeout(() => setArmed(notice.id), PAGE_NOTICE_ARM_MS);
    return () => clearTimeout(timer);
  }, [notice.id]);
  const { origin } = notice;
  return (
    <div className="notice page-notice" role="status">
      <span>
        {words[notice.kind]}
        {origin !== undefined && (
          <>
            {" It leads to "}
            <b title={origin}>
              {origin.length > SHOWN_ORIGIN
                ? `…${origin.slice(-SHOWN_ORIGIN)}`
                : origin}
            </b>
          </>
        )}
      </span>
      {step && (
        <button
          disabled={armed !== notice.id}
          onClick={() => onAnswer(step[0], notice.id)}
        >
          {step[1]}
        </button>
      )}
      <button onClick={() => onAnswer("dismiss", notice.id)}>Dismiss</button>
    </div>
  );
}
