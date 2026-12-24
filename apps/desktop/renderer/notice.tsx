import type { PageNotice } from "../../../src/pkg/ipc/runtime";

const words: Readonly<Record<PageNotice["kind"], string>> = {
  "link-refused": "This link is not opened inside Farol.",
  "address-refused":
    "The page tried to open an address that Farol does not open.",
  "sign-in-failed": "The sign-in page did not open.",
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
  return (
    <div className="notice page-notice" role="status">
      <span>
        {words[notice.kind]}
        {notice.origin === undefined ? "" : ` It leads to ${notice.origin}.`}
      </span>
      {step && (
        <button onClick={() => onAnswer(step[0], notice.id)}>{step[1]}</button>
      )}
      <button onClick={() => onAnswer("dismiss", notice.id)}>Dismiss</button>
    </div>
  );
}
