//go:build windows

package examine

import "testing"

// The space check uses the bytes available to the caller (a quota applies), never the volume total or
// the total free bytes.
func TestCallerAvailableIsTheQuotaAwareNumber(t *testing.T) {
	for _, tc := range []struct{ free, total, totalFree uint64 }{
		{10, 100, 50},
		{0, 100, 50},
		{50, 100, 50},
		{7, 7, 90},
	} {
		if got := callerAvailable(tc.free, tc.total, tc.totalFree); got != tc.free {
			t.Errorf("callerAvailable(%d, %d, %d) = %d, want the caller-available %d", tc.free, tc.total, tc.totalFree, got, tc.free)
		}
	}
}

// diskFree is the caller-available number of the volume. Other programs change the free space at any moment, so it is
// compared only when the volume reads the same before and after it.
func TestDiskFreeIsWhatTheCallerMayUse(t *testing.T) {
	dir := t.TempDir()
	for range 1000 {
		free, total, totalFree, err := diskFreeEx(dir)
		if err != nil {
			t.Fatal(err)
		}
		got, err := diskFree(dir)
		if err != nil {
			t.Fatal(err)
		}
		if again, _, againFree, err := diskFreeEx(dir); err != nil {
			t.Fatal(err)
		} else if again != free || againFree != totalFree {
			continue
		}
		if uint64(got) != free || free > totalFree || totalFree > total {
			t.Errorf("diskFree = %d, want the caller-available %d (total free %d, volume %d)", got, free, totalFree, total)
		}
		return
	}
	t.Fatal("the free space of the volume changed during each of 1000 readings")
}
