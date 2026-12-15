package platform

import "time"

// Clock abstracts time.Now so workflows and connectors can be tested deterministically.
type Clock interface {
	Now() time.Time
}

// RealClock is the production Clock backed by the system clock.
type RealClock struct{}

func (RealClock) Now() time.Time { return time.Now().UTC() }
