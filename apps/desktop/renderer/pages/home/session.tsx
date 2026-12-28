// The notice of a new session whose tools are limited.

export function LimitedSession() {
  return (
    <section
      className="home-status-card home-health-warning"
      role="status"
      aria-label="New session with limited tools"
    >
      <div>
        <h2>New session · tools limited</h2>
        <p>
          Your setup and previous activity are saved. File changes and commands
          are paused until their current resources can be confirmed safe.
        </p>
      </div>
    </section>
  );
}
