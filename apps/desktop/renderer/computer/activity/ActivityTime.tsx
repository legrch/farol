export function ActivityTime({
  at,
  compact = false,
}: {
  at: number;
  compact?: boolean;
}) {
  const date = new Date(at);
  if (!Number.isFinite(date.getTime())) return <span>Time unavailable</span>;
  return (
    <time dateTime={date.toISOString()}>
      {compact
        ? date.toLocaleTimeString(undefined, {
            hour: "2-digit",
            minute: "2-digit",
          })
        : date.toLocaleString()}
    </time>
  );
}
