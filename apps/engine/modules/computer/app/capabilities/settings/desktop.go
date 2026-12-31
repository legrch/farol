package settings

import "context"

// Measures lets what is measured of the chosen Codex travel beside the saved facts
// where the launch may control tasks. One that may not still has it checked while
// unfinished says that the owner may have to stop a task an earlier one made.
func Measures(writer *Capability, control bool, unfinished func() bool) {
	if writer == nil {
		return
	}
	writer.Enable(context.Background(), control)
	owe(writer, unfinished)
}

// StopOwnWork ends what the writer does by itself, before the publication is closed:
// a Restore that met it closed would lose the writer, and a check of the chosen
// Codex amends it.
func StopOwnWork(s *Capability) error {
	return s.StopOwnWork(context.Background())
}

// RetireSettings ends the writer's own work and the waiting of the desktop for the
// next state, for a runtime that retires or closes.
func RetireSettings(s *Capability) error {
	if err := StopOwnWork(s); err != nil {
		return err
	}
	s.Quiesce(context.Background())
	return nil
}

// Initialize reads and migrates the settings before the desktop can use them.
func Initialize(ctx context.Context, writer *Capability, fresh bool) error {
	writer.Initialize(ctx, fresh)
	return nil
}
