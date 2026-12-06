//go:build race

package automation_test

// The race detector slows the sandbox several times over, so tests that time
// a run against its real limits skip under it; the ordinary run keeps them.
const raceDetector = true
