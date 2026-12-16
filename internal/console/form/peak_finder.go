package form

import (
	"time"

	"github.com/elenaochkina/dbtest/benchmark/peakfinder"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// defaultPeakFinder returns the peak throughput workflow input the form starts from.
func defaultPeakFinder() workflows.PeakThroughputWorkflowConfig {
	return workflows.PeakThroughputWorkflowConfig{
		Cloud:         provider.Local,
		Provider:      provider.Docker,
		Request:       defaultRequest(provider.Docker),
		BenchmarkTool: "pgbench",
		Warehouses:    32,
		Scale:         200,
		RampUp:        30 * time.Second,
		Duration:      10 * time.Minute,
		PeakFinder: peakfinder.Config{MinClients: 1, MaxClients: 512, Resolution: 4, MaxTrials: 16,
			Tolerance: 0.03, Threshold: 0.95},
		BuildTimeout: time.Hour,
	}
}

// openPeakFinderForm returns the peak finder form on its first step, filled with the peak finder defaults.
func openPeakFinderForm(parent Form) Form {
	type config = workflows.PeakThroughputWorkflowConfig
	of := func(cfg *config) database { return database{&cfg.Cloud, &cfg.Provider, &cfg.Request} }
	scale := integerStep("scale", "scale", 1, func(cfg *config) *int { return &cfg.Scale })
	scale.when = func(f form[config]) bool { return f.cfg.BenchmarkTool == "pgbench" }
	warehouses := integerStep("warehouses", "warehouses", 1, func(cfg *config) *int { return &cfg.Warehouses })
	warehouses.when = func(f form[config]) bool { return f.cfg.BenchmarkTool == "hammerdb" }
	steps := append(databaseSteps(of), step[config]{
		name:    "tool",
		label:   "tool",
		options: func(form[config]) []string { return []string{"pgbench", "hammerdb"} },
		get:     func(f form[config]) string { return f.cfg.BenchmarkTool },
		set: func(f *form[config], text string) error {
			f.cfg.BenchmarkTool = text
			return nil
		},
	}, scale, warehouses,
		validPeakFinder(integerStep("min clients", "min clients", 1, func(cfg *config) *int { return &cfg.PeakFinder.MinClients })),
		validPeakFinder(integerStep("max clients", "max clients", 1, func(cfg *config) *int { return &cfg.PeakFinder.MaxClients })),
		validPeakFinder(integerStep("max trials", "max trials", 1, func(cfg *config) *int { return &cfg.PeakFinder.MaxTrials })),
		durationStep("warm-up", "warm-up", 0, func(cfg *config) *time.Duration { return &cfg.RampUp }),
		durationStep("duration", "duration", time.Minute, func(cfg *config) *time.Duration { return &cfg.Duration }),
		durationStep("build timeout", "build timeout", time.Minute, func(cfg *config) *time.Duration { return &cfg.BuildTimeout }),
	)
	steps = append(steps, sizeSteps(of)...)
	for _, s := range []step[config]{
		validPeakFinder(integerStep("resolution", "resolution", 1, func(cfg *config) *int { return &cfg.PeakFinder.Resolution })),
		validPeakFinder(decimalStep("tolerance", "tolerance", 0, func(cfg *config) *float64 { return &cfg.PeakFinder.Tolerance })),
		validPeakFinder(decimalStep("threshold", "threshold", 0, func(cfg *config) *float64 { return &cfg.PeakFinder.Threshold })),
	} {
		s.custom = true
		steps = append(steps, s)
	}
	return openForm("max throughput benchmark", defaultPeakFinder(), steps, func(cfg config) service.Workflow {
		return service.Workflow{Name: "peakfinder", Cloud: cfg.Cloud, Provider: cfg.Provider,
			Function: workflows.PeakThroughputWorkflow, Config: cfg}
	}, parent)
}

// validPeakFinder returns s with a set that refuses, and does not keep, a value
// that makes the peak finder limits invalid.
func validPeakFinder(s step[workflows.PeakThroughputWorkflowConfig]) step[workflows.PeakThroughputWorkflowConfig] {
	set := s.set
	s.set = func(f *form[workflows.PeakThroughputWorkflowConfig], text string) error {
		before := f.cfg.PeakFinder
		if err := set(f, text); err != nil {
			return err
		}
		if err := f.cfg.PeakFinder.Validate(); err != nil {
			f.cfg.PeakFinder = before
			return err
		}
		return nil
	}
	return s
}
