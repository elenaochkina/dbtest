package workflows

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestStartWorkflowSkillInputs decodes each input file of the start-workflow
// skill into its workflow's config, refusing fields the config does not have.
func TestStartWorkflowSkillInputs(t *testing.T) {
	dir := filepath.Join("..", "..", ".claude", "skills", "start-workflow", "inputs")
	var peakThroughput PeakThroughputWorkflowConfig
	for file, config := range map[string]any{
		"recovery.json":   &RecoveryWorkflowConfig{},
		"pgbench.json":    &PgbenchWorkflowConfig{},
		"hammerdb.json":   &HammerDBWorkflowConfig{},
		"peakfinder.json": &peakThroughput,
	} {
		data, err := os.ReadFile(filepath.Join(dir, file))
		if err != nil {
			t.Fatal(err)
		}
		decoder := json.NewDecoder(bytes.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(config); err != nil {
			t.Errorf("%s: %v", file, err)
		}
	}
	if err := peakThroughput.PeakFinder.Validate(); err != nil {
		t.Errorf("peakfinder.json: %v", err)
	}
}
