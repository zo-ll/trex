//go:build race

package app

// raceEnabled: the race detector adds allocations that tests cannot count.
const raceEnabled = true
