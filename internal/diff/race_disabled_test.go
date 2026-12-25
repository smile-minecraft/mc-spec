//go:build !race

package diff

// raceDetectorEnabled reports whether this test binary was built with -race.
const raceDetectorEnabled = false
