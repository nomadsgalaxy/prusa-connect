package echo

import "time"

// SetStreamIdle shortens the window a stalled transfer is given, so a test
// sees a stalled device cut off without waiting a minute. Call it before a
// device connects.
func SetStreamIdle(d *Driver, window time.Duration) { d.streamIdle = window }
