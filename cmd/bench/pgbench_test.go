package main

import (
	"maps"
	"testing"
)

func TestWorkloadVariablesFlag(t *testing.T) {
	vars := workloadVariables{}
	for _, text := range []string{"batch=100", "accounts=20000000"} {
		if err := vars.Set(text); err != nil {
			t.Fatal(err)
		}
	}
	if want := (workloadVariables{"batch": 100, "accounts": 20000000}); !maps.Equal(vars, want) {
		t.Fatalf("got %v, want %v", vars, want)
	}
	if vars.String() != "accounts=20000000,batch=100" {
		t.Fatalf("String() = %q", vars.String())
	}
	for _, bad := range []string{"batch", "=5", "batch=many"} {
		if err := vars.Set(bad); err == nil {
			t.Fatalf("Set(%q) succeeded, want an error", bad)
		}
	}
}

func TestPgbenchVariables(t *testing.T) {
	for _, test := range []struct {
		workload string
		vars     workloadVariables
		want     map[string]int
	}{
		{"tpcb-like", workloadVariables{}, map[string]int{"scale": 200}},
		{"tpcb-like", workloadVariables{"scale": 50}, map[string]int{"scale": 50}},
		{"local/dbos-queue", workloadVariables{"batch": 10}, map[string]int{"batch": 10}},
		{"tpcb-wide", workloadVariables{}, map[string]int{}},
	} {
		if got := pgbenchVariables(test.workload, 200, test.vars); !maps.Equal(got, test.want) {
			t.Errorf("%s %v: got %v, want %v", test.workload, test.vars, got, test.want)
		}
	}
}
