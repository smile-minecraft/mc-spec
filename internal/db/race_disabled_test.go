//go:build !race

package db

// raceDetectorEnabled reports whether this test binary was built with -race.
const raceDetectorEnabled = false
