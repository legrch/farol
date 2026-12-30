package authority

import "context"

// Changing asks the current reservation each time settings are read.
func (r *Reservation) Changing() bool { return r.Held(context.Background()) }

// Busy samples the reservation made at admission.
func (r Reservation) Busy() bool { return r.Changing() }
