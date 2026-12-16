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

// singleBenchmark is the single benchmark form's input: the database, the
// tool, and the workflow input of each tool.
type singleBenchmark struct {
	cloud     provider.CloudName
	dbService provider.DBServiceName
	request   provider.ProvisionRequest
	tool      string
	pgbench   workflows.PgbenchWorkflowConfig
	hammerdb  workflows.HammerDBWorkflowConfig
}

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

// defaultSingleBenchmark returns pgbench on local Docker with both tools' defaults.
func defaultSingleBenchmark() singleBenchmark {
	return singleBenchmark{
		cloud:     provider.Local,
		dbService: provider.Docker,
		request:   defaultRequest(provider.Docker),
		tool:      "pgbench",
		pgbench:   defaultPgbench(),
		hammerdb:  defaultHammerDB(),
	}
}

// openSingleBenchmarkForm returns the single benchmark form on its first step.
// It asks the database, then the tool and that tool's load, and starts
// PgbenchWorkflow or HammerDBWorkflow.
func openSingleBenchmarkForm(parent Form) Form {
	type config = singleBenchmark
	of := func(cfg *config) database { return database{&cfg.cloud, &cfg.dbService, &cfg.request} }
	steps := append(databaseSteps(of), step[config]{
		name:    "tool",
		label:   "tool",
		options: func(form[config]) []string { return []string{"pgbench", "hammerdb"} },
		get:     func(f form[config]) string { return f.cfg.tool },
		set: func(f *form[config], text string) error {
			f.cfg.tool = text
			return nil
		},
	})
	steps = append(steps, forTool("pgbench", []step[config]{{
		name:    "workload",
		label:   "workload",
		hint:    "a local/ workload runs only if the bench image was built with it",
		options: func(form[config]) []string { return pgbench.WorkloadNames() },
		get:     func(f form[config]) string { return f.cfg.pgbench.Workload },
		set: func(f *form[config], text string) error {
			if text == f.cfg.pgbench.Workload {
				return nil
			}
			workload, err := pgbench.LoadWorkload(text, nil)
			if err != nil {
				return err
			}
			f.cfg.pgbench.Workload, f.cfg.pgbench.WorkloadVariables = text, workload.Variables
			return nil
		},
		more: workloadVariableSteps,
	},
		clientListStep("clients", "clients", func(cfg *config) *[]int { return &cfg.pgbench.Clients }),
	})...)
	steps = append(steps, forTool("hammerdb", []step[config]{
		integerStep("warehouses", "warehouses", 1, func(cfg *config) *int { return &cfg.hammerdb.Warehouses }),
		integerStep("virtual users", "virtual users", 1, func(cfg *config) *int { return &cfg.hammerdb.VirtualUsers }),
	})...)
	steps = append(steps,
		integerStep("repetitions", "repetitions", 1, func(cfg *config) *int {
			if cfg.tool == "hammerdb" {
				return &cfg.hammerdb.Repetitions
			}
			return &cfg.pgbench.Repetitions
		}),
		durationStep("warm-up", "warm-up", 0, func(cfg *config) *time.Duration {
			if cfg.tool == "hammerdb" {
				return &cfg.hammerdb.RampUp
			}
			return &cfg.pgbench.RampUp
		}),
		durationStep("duration", "duration", time.Minute, func(cfg *config) *time.Duration {
			if cfg.tool == "hammerdb" {
				return &cfg.hammerdb.Duration
			}
			return &cfg.pgbench.Duration
		}),
		durationStep("build timeout", "build timeout", time.Minute, func(cfg *config) *time.Duration {
			if cfg.tool == "hammerdb" {
				return &cfg.hammerdb.BuildTimeout
			}
			return &cfg.pgbench.BuildTimeout
		}),
	)
	steps = append(steps, sizeSteps(of)...)
	return openForm("single benchmark", defaultSingleBenchmark(), steps, startSingleBenchmark, parent)
}

// startSingleBenchmark copies the database into the chosen tool's input and
// returns that tool's workflow.
func startSingleBenchmark(cfg singleBenchmark) service.Workflow {
	if cfg.tool == "hammerdb" {
		run := cfg.hammerdb
		run.Cloud, run.Provider, run.Request = cfg.cloud, cfg.dbService, cfg.request
		return service.Workflow{Name: "hammerdb", Cloud: run.Cloud, Provider: run.Provider,
			Function: workflows.HammerDBWorkflow, Config: run}
	}
	run := cfg.pgbench
	run.Cloud, run.Provider, run.Request = cfg.cloud, cfg.dbService, cfg.request
	return service.Workflow{Name: "pgbench", Cloud: run.Cloud, Provider: run.Provider,
		Function: workflows.PgbenchWorkflow, Config: run}
}

// forTool returns steps asked only when tool is chosen, together with the
// steps their more adds.
func forTool(tool string, steps []step[singleBenchmark]) []step[singleBenchmark] {
	for index := range steps {
		steps[index].when = func(f form[singleBenchmark]) bool { return f.cfg.tool == tool }
		if more := steps[index].more; more != nil {
			steps[index].more = func(f form[singleBenchmark]) []step[singleBenchmark] {
				return forTool(tool, more(f))
			}
		}
	}
	return steps
}

// workloadVariableSteps returns one step for each variable of the chosen pgbench workload.
func workloadVariableSteps(f form[singleBenchmark]) []step[singleBenchmark] {
	var steps []step[singleBenchmark]
	for _, variable := range slices.Sorted(maps.Keys(f.cfg.pgbench.WorkloadVariables)) {
		steps = append(steps, step[singleBenchmark]{
			name:  "workload " + variable,
			label: "  " + variable,
			kind:  integer,
			get: func(f form[singleBenchmark]) string {
				return strconv.Itoa(f.cfg.pgbench.WorkloadVariables[variable])
			},
			set: func(f *form[singleBenchmark], text string) error {
				value, err := strconv.Atoi(text)
				if err != nil || value < 1 {
					return errors.New("enter a whole number, 1 or more")
				}
				f.cfg.pgbench.WorkloadVariables = maps.Clone(f.cfg.pgbench.WorkloadVariables)
				f.cfg.pgbench.WorkloadVariables[variable] = value
				return nil
			},
		})
	}
	return steps
}
