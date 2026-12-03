//go:build !race

package tui

// raceEnabled lets slow randomized tests run fewer cases under -race.
const raceEnabled = false
