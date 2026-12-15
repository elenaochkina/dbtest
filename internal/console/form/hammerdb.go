package form

import (
	"time"

	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// defaultHammerDB returns the hammerdb workflow input the form starts from.
func defaultHammerDB() workflows.HammerDBWorkflowConfig {
	return workflows.HammerDBWorkflowConfig{
		Cloud:        provider.Local,
		Provider:     provider.Docker,
		Request:      defaultRequest(provider.Docker),
		Warehouses:   32,
		VirtualUsers: 16,
		Repetitions:  3,
		RampUp:       2 * time.Minute,
		Duration:     5 * time.Minute,
		BuildTimeout: time.Hour,
	}
}

// openHammerDBForm returns the hammerdb form on its first step, filled with the hammerdb defaults.
func openHammerDBForm(parent Form) Form {
	type config = workflows.HammerDBWorkflowConfig
	of := func(cfg *config) database { return database{&cfg.Cloud, &cfg.Provider, &cfg.Request} }
	steps := append(databaseSteps(of),
		integerStep("warehouses", "warehouses", 1, func(cfg *config) *int { return &cfg.Warehouses }),
		integerStep("virtual users", "virtual users", 1, func(cfg *config) *int { return &cfg.VirtualUsers }),
		integerStep("repetitions", "repetitions", 1, func(cfg *config) *int { return &cfg.Repetitions }),
		durationStep("warm-up", "warm-up", 0, func(cfg *config) *time.Duration { return &cfg.RampUp }),
		durationStep("duration", "duration", time.Minute, func(cfg *config) *time.Duration { return &cfg.Duration }),
		durationStep("build timeout", "build timeout", time.Minute, func(cfg *config) *time.Duration { return &cfg.BuildTimeout }),
	)
	steps = append(steps, sizeSteps(of)...)
	return openForm("hammerdb", defaultHammerDB(), steps, func(cfg config) service.Workflow {
		return service.Workflow{Name: "hammerdb", Cloud: cfg.Cloud, Provider: cfg.Provider,
			Function: workflows.HammerDBWorkflow, Config: cfg}
	}, parent)
}
