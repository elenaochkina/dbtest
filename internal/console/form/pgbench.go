package form

import (
	"errors"
	"maps"
	"slices"
	"strconv"
	"time"

	"github.com/elenaochkina/dbtest/benchmark/pgbench"
	"github.com/elenaochkina/dbtest/internal/service"
	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/temporal/workflows"
)

// defaultPgbench returns the pgbench workflow input the form starts from.
func defaultPgbench() workflows.PgbenchWorkflowConfig {
	return workflows.PgbenchWorkflowConfig{
		Cloud:             provider.Local,
		Provider:          provider.Docker,
		Request:           defaultRequest(provider.Docker),
		Workload:          "tpcb-like",
		WorkloadVariables: map[string]int{"scale": 200},
		Clients:           []int{8, 32, 128, 256, 512},
		Repetitions:       1,
		RampUp:            30 * time.Second,
		Duration:          10 * time.Minute,
		BuildTimeout:      time.Hour,
	}
}

// openPgbenchForm returns the pgbench form on its first step, filled with the pgbench defaults.
func openPgbenchForm(parent Form) Form {
	type config = workflows.PgbenchWorkflowConfig
	of := func(cfg *config) database { return database{&cfg.Cloud, &cfg.Provider, &cfg.Request} }
	steps := append(databaseSteps(of), step[config]{
		name:    "workload",
		label:   "workload",
		hint:    "a local/ workload runs only if the bench image was built with it",
		options: func(form[config]) []string { return pgbench.WorkloadNames() },
		get:     func(f form[config]) string { return f.cfg.Workload },
		set: func(f *form[config], text string) error {
			if text == f.cfg.Workload {
				return nil
			}
			workload, err := pgbench.LoadWorkload(text, nil)
			if err != nil {
				return err
			}
			f.cfg.Workload, f.cfg.WorkloadVariables = text, workload.Variables
			return nil
		},
		more: workloadVariableSteps,
	},
		clientListStep("clients", "clients", func(cfg *config) *[]int { return &cfg.Clients }),
		integerStep("repetitions", "repetitions", 1, func(cfg *config) *int { return &cfg.Repetitions }),
		durationStep("warm-up", "warm-up", 0, func(cfg *config) *time.Duration { return &cfg.RampUp }),
		durationStep("duration", "duration", time.Minute, func(cfg *config) *time.Duration { return &cfg.Duration }),
		durationStep("build timeout", "build timeout", time.Minute, func(cfg *config) *time.Duration { return &cfg.BuildTimeout }),
	)
	steps = append(steps, sizeSteps(of)...)
	return openForm("pgbench", defaultPgbench(), steps, func(cfg config) service.Workflow {
		return service.Workflow{Name: "pgbench", Cloud: cfg.Cloud, Provider: cfg.Provider,
			Function: workflows.PgbenchWorkflow, Config: cfg}
	}, parent)
}

// workloadVariableSteps returns one step for each variable of the chosen workload.
func workloadVariableSteps(f form[workflows.PgbenchWorkflowConfig]) []step[workflows.PgbenchWorkflowConfig] {
	var steps []step[workflows.PgbenchWorkflowConfig]
	for _, variable := range slices.Sorted(maps.Keys(f.cfg.WorkloadVariables)) {
		steps = append(steps, step[workflows.PgbenchWorkflowConfig]{
			name:  "workload " + variable,
			label: "  " + variable,
			kind:  integer,
			get: func(f form[workflows.PgbenchWorkflowConfig]) string {
				return strconv.Itoa(f.cfg.WorkloadVariables[variable])
			},
			set: func(f *form[workflows.PgbenchWorkflowConfig], text string) error {
				value, err := strconv.Atoi(text)
				if err != nil || value < 1 {
					return errors.New("enter a whole number, 1 or more")
				}
				f.cfg.WorkloadVariables = maps.Clone(f.cfg.WorkloadVariables)
				f.cfg.WorkloadVariables[variable] = value
				return nil
			},
		})
	}
	return steps
}
