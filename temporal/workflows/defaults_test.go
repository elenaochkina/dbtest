package workflows

import "testing"

// TestDefaults decodes every defaults file and validates the peak finder settings.
func TestDefaults(t *testing.T) {
	DefaultRecoveryConfig()
	DefaultPgbenchConfig()
	DefaultHammerDBConfig()
	if err := DefaultPeakThroughputConfig().PeakFinder.Validate(); err != nil {
		t.Errorf("peakfinder.json: %v", err)
	}
}
