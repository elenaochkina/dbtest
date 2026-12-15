package form

import (
	"time"

	"github.com/elenaochkina/dbtest/experiment/search"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// defaultSearch returns the search workflow input the form starts from.
func defaultSearch() workflows.SearchWorkflowConfig {
	return workflows.SearchWorkflowConfig{
		Cloud:      provider.Local,
		Provider:   provider.Docker,
		Request:    defaultRequest(provider.Docker),
		Tool:       "pgbench",
		Warehouses: 32,
		Scale:      200,
		RampUp:     30 * time.Second,
		Duration:   10 * time.Minute,
		Search: search.Config{MinClients: 1, MaxClients: 512, Resolution: 4, MaxTrials: 16,
			Tolerance: 0.03, Threshold: 0.95},
		BuildTimeout: time.Hour,
	}
}

// openSearchForm returns the search form on its first step, filled with the search defaults.
func openSearchForm(parent Form) Form {
	type config = workflows.SearchWorkflowConfig
	of := func(cfg *config) database { return database{&cfg.Cloud, &cfg.Provider, &cfg.Request} }
	scale := integerStep("scale", "scale", 1, func(cfg *config) *int { return &cfg.Scale })
	scale.when = func(f form[config]) bool { return f.cfg.Tool == "pgbench" }
	warehouses := integerStep("warehouses", "warehouses", 1, func(cfg *config) *int { return &cfg.Warehouses })
	warehouses.when = func(f form[config]) bool { return f.cfg.Tool == "hammerdb" }
	steps := append(databaseSteps(of), step[config]{
		name:    "tool",
		label:   "tool",
		options: func(form[config]) []string { return []string{"pgbench", "hammerdb"} },
		get:     func(f form[config]) string { return f.cfg.Tool },
		set: func(f *form[config], text string) error {
			f.cfg.Tool = text
			return nil
		},
	}, scale, warehouses,
		validSearch(integerStep("min clients", "min clients", 1, func(cfg *config) *int { return &cfg.Search.MinClients })),
		validSearch(integerStep("max clients", "max clients", 1, func(cfg *config) *int { return &cfg.Search.MaxClients })),
		validSearch(integerStep("max trials", "max trials", 1, func(cfg *config) *int { return &cfg.Search.MaxTrials })),
		durationStep("warm-up", "warm-up", 0, func(cfg *config) *time.Duration { return &cfg.RampUp }),
		durationStep("duration", "duration", time.Minute, func(cfg *config) *time.Duration { return &cfg.Duration }),
		durationStep("build timeout", "build timeout", time.Minute, func(cfg *config) *time.Duration { return &cfg.BuildTimeout }),
	)
	steps = append(steps, sizeSteps(of)...)
	for _, s := range []step[config]{
		validSearch(integerStep("resolution", "resolution", 1, func(cfg *config) *int { return &cfg.Search.Resolution })),
		validSearch(decimalStep("tolerance", "tolerance", 0, func(cfg *config) *float64 { return &cfg.Search.Tolerance })),
		validSearch(decimalStep("threshold", "threshold", 0, func(cfg *config) *float64 { return &cfg.Search.Threshold })),
	} {
		s.custom = true
		steps = append(steps, s)
	}
	return openForm("search", defaultSearch(), steps, func(cfg config) service.Workflow {
		return service.Workflow{Name: "search", Cloud: cfg.Cloud, Provider: cfg.Provider,
			Function: workflows.SearchWorkflow, Config: cfg}
	}, parent)
}

// validSearch returns s with a set that refuses, and does not keep, a value
// that makes the search limits invalid.
func validSearch(s step[workflows.SearchWorkflowConfig]) step[workflows.SearchWorkflowConfig] {
	set := s.set
	s.set = func(f *form[workflows.SearchWorkflowConfig], text string) error {
		before := f.cfg.Search
		if err := set(f, text); err != nil {
			return err
		}
		if err := f.cfg.Search.Validate(); err != nil {
			f.cfg.Search = before
			return err
		}
		return nil
	}
	return s
}
