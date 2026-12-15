package console

import (
	"time"

	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/dbservice"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// defaultRecovery returns the recovery workflow input the form starts from.
func defaultRecovery() workflows.RecoveryWorkflowConfig {
	return workflows.RecoveryWorkflowConfig{
		Cloud:       provider.Local,
		Provider:    provider.Docker,
		Request:     defaultRequest(provider.Docker),
		Disruption:  provider.Crash,
		Repetitions: 3,
		Settle:      30 * time.Second,
		Scale:       1,
	}
}

// openRecoveryForm returns the recovery form on its first step, filled with the recovery defaults.
func openRecoveryForm(parent workflowForm) workflowForm {
	type config = workflows.RecoveryWorkflowConfig
	of := func(cfg *config) database { return database{&cfg.Cloud, &cfg.Provider, &cfg.Request} }
	steps := append(databaseSteps(of), step[config]{
		name:  "disruption",
		label: "disruption",
		options: func(f form[config]) []string {
			var labels []string
			for _, disruption := range dbservice.Disruptions(f.cfg.Provider, f.cfg.Request) {
				labels = append(labels, string(disruption))
			}
			return labels
		},
		get: func(f form[config]) string { return string(f.cfg.Disruption) },
		set: func(f *form[config], text string) error {
			f.cfg.Disruption = provider.Disruption(text)
			return nil
		},
	}, wholeNumberStep("repetitions", "repetitions", 1, func(cfg *config) *int { return &cfg.Repetitions }))
	steps = append(steps, sizeSteps(of)...)
	scale := wholeNumberStep("scale", "scale", 1, func(cfg *config) *int { return &cfg.Scale })
	scale.custom = true
	return openForm("recovery", defaultRecovery(), append(steps, scale), func(cfg config) service.Workflow {
		return service.Workflow{Name: "recovery", Cloud: cfg.Cloud, Provider: cfg.Provider,
			Function: workflows.RecoveryWorkflow, Config: cfg}
	}, parent)
}
