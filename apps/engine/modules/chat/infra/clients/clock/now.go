package clock

import "time"

func (Client) Now() time.Time {
	return time.Now()
}
