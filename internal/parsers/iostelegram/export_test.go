package iostelegram

import "io"

// Exports for the external tests (plan 4I6 Task 6).

// GateVerdict is gateMain: the verdict of the main file alone, its failed rules, byte 20 (-1 when the rules did not
// run) and whether the file holds a page 1.
func GateVerdict(r io.ReaderAt, size int64) (v string, failed []string, reserved int, page1 bool, err error) {
	g, page1, err := gateMain(r, size)
	return string(g.Verdict), g.Failed, g.Reserved, page1, err
}

// The facts.go constants (TestTelegramIOSFactsMatchTheCode).
const (
	PostboxVersionRead      = postboxVersionRead
	CompactT0               = compactT0
	CompactT2               = compactT2
	CompactT7               = compactT7
	CompactT16              = compactT16
	UnitKeyTimestamp        = unitKeyTimestamp
	UnitEditDate            = unitEditDate
	UnitCallDuration        = unitCallDuration
	UnitAutoremoveTimeout   = unitAutoremoveTimeout
	UnitAutoremoveCountdown = unitAutoremoveCountdown
)
