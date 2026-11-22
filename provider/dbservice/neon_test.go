package dbservice

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/elenaochkina/dbtest/provider"
	"github.com/elenaochkina/dbtest/provider/cloud"
	awscloud "github.com/elenaochkina/dbtest/provider/cloud/aws"
)

func TestNeonRegistersInAWS(t *testing.T) {
	registration, ok := Get(provider.Neon)
	if !ok || !slices.Equal(registration.Clouds(), []provider.CloudName{provider.AWS}) || registration.SupportsHighAvailability() {
		t.Fatalf("Get(neon) = %+v, %v", registration, ok)
	}
	if !cloud.Supports(provider.AWS, provider.Neon) {
		t.Error("aws does not support neon")
	}
	for _, req := range []provider.ProvisionRequest{{}, {HighAvailability: true}} {
		if got := registration.Disruptions(req); !slices.Equal(got, []provider.Disruption{provider.Restart}) {
			t.Errorf("Disruptions(%+v) = %v", req, got)
		}
	}
}

func TestNeonBuildRejectsOtherCloud(t *testing.T) {
	t.Setenv("NEON_API_KEY", "key")
	if _, err := (neonRegistration{}).Build(testCloud{name: provider.GCP}, nil); err == nil {
		t.Fatal("Build returned no error for a non-AWS cloud")
	}
}

func TestNeonBuildNeedsAPIKeyAndOrgID(t *testing.T) {
	t.Setenv("AWS_REGION", "us-west-2")
	c, err := awscloud.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ apiKey, orgID string }{{"", "org-1"}, {"key", ""}} {
		t.Setenv("NEON_API_KEY", tc.apiKey)
		t.Setenv("NEON_ORG_ID", tc.orgID)
		if _, err := (neonRegistration{}).Build(c, nil); err == nil {
			t.Errorf("Build returned no error with NEON_API_KEY=%q NEON_ORG_ID=%q", tc.apiKey, tc.orgID)
		}
	}
}

func TestNeonComputeUnits(t *testing.T) {
	for _, tc := range []struct {
		req  provider.ProvisionRequest
		want float64
	}{
		{provider.ProvisionRequest{VCPU: 2, MemoryMiB: 8192}, 2},
		{provider.ProvisionRequest{VCPU: 0.25, MemoryMiB: 1024}, 0.25},
		{provider.ProvisionRequest{VCPU: 0.5, MemoryMiB: 1024}, 0.5},
		{provider.ProvisionRequest{VCPU: 1, MemoryMiB: 8192}, 2},
		{provider.ProvisionRequest{VCPU: 3, MemoryMiB: 8192}, 3},
		{provider.ProvisionRequest{VCPU: 64, MemoryMiB: 8192}, 16},
	} {
		if got := neonComputeUnits(tc.req); got != tc.want {
			t.Errorf("neonComputeUnits(%+v) = %v, want %v", tc.req, got, tc.want)
		}
	}
}

func TestNeonProvisionCreatesFixedSizeProject(t *testing.T) {
	fake := &fakeNeon{polls: 2}
	service := newTestNeon(t, fake)

	cluster, err := service.Provision(t.Context(), provider.ProvisionRequest{VCPU: 2, MemoryMiB: 8192, PostgresVersion: "18"}, "dbtest-run", "ignored")
	if err != nil {
		t.Fatal(err)
	}
	want := provider.PGConnInfo{Host: "ep-1.us-west-2.aws.neon.tech", Port: 5432, Database: "neondb", User: "neondb_owner"}
	if cluster.ID != "dbtest-run" || cluster.PublicConnInfo != want || cluster.PrivateConnInfo != want || cluster.Password != "generated" {
		t.Errorf("cluster = %+v", cluster)
	}
	if len(fake.created) != 1 {
		t.Fatalf("created %d projects, want 1", len(fake.created))
	}
	project := fake.created[0]["project"].(map[string]any)
	settings := project["default_endpoint_settings"].(map[string]any)
	if project["region_id"] != "aws-us-west-2" || project["pg_version"] != 18.0 ||
		settings["autoscaling_limit_min_cu"] != 2.0 || settings["autoscaling_limit_max_cu"] != 2.0 ||
		settings["suspend_timeout_seconds"] != -1.0 {
		t.Errorf("create body = %v", project)
	}
}

func TestNeonProvisionReusesProject(t *testing.T) {
	fake := &fakeNeon{projects: map[string]string{"p-1": "dbtest-run"}}
	service := newTestNeon(t, fake)

	cluster, err := service.Provision(t.Context(), provider.ProvisionRequest{VCPU: 2, MemoryMiB: 8192, PostgresVersion: "18"}, "dbtest-run", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.created) != 0 || cluster.Password != "generated" {
		t.Errorf("created %d projects, cluster = %+v", len(fake.created), cluster)
	}
}

func TestNeonProvisionRejectsHighAvailability(t *testing.T) {
	fake := &fakeNeon{}
	service := newTestNeon(t, fake)
	if _, err := service.Provision(t.Context(), provider.ProvisionRequest{VCPU: 2, MemoryMiB: 8192, PostgresVersion: "18", HighAvailability: true}, "dbtest-run", ""); err == nil {
		t.Fatal("Provision returned no error for a standby")
	}
	if len(fake.created) != 0 {
		t.Error("created a project")
	}
}

func TestNeonProvisionDeletesProjectWhenOperationFails(t *testing.T) {
	fake := &fakeNeon{fail: true}
	service := newTestNeon(t, fake)
	if _, err := service.Provision(t.Context(), provider.ProvisionRequest{VCPU: 2, MemoryMiB: 8192, PostgresVersion: "18"}, "dbtest-run", ""); err == nil {
		t.Fatal("Provision returned no error for a failed operation")
	}
	if len(fake.projects) != 0 || len(fake.deleted) != 1 {
		t.Errorf("projects = %v, deleted = %v", fake.projects, fake.deleted)
	}
}

func TestNeonDeprovisionByName(t *testing.T) {
	fake := &fakeNeon{projects: map[string]string{"p-1": "dbtest-run", "p-2": "dbtest-run-2"}}
	service := newTestNeon(t, fake)

	if err := service.Deprovision(t.Context(), "dbtest-run"); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(fake.deleted, []string{"p-1"}) {
		t.Errorf("deleted = %v, want [p-1]", fake.deleted)
	}
	if err := service.Deprovision(t.Context(), "dbtest-run"); err != nil {
		t.Errorf("second deprovision of a deleted project: %v", err)
	}
}

func TestNeonCallRetriesLocked(t *testing.T) {
	fake := &fakeNeon{locked: 3, projects: map[string]string{"p-1": "dbtest-run"}}
	service := newTestNeon(t, fake)
	if err := service.Deprovision(t.Context(), "dbtest-run"); err != nil {
		t.Fatal(err)
	}
	if fake.locked != 0 || len(fake.deleted) != 1 {
		t.Errorf("locked = %d, deleted = %v", fake.locked, fake.deleted)
	}
}

func TestNeonRestart(t *testing.T) {
	fake := &fakeNeon{polls: 1, projects: map[string]string{"p-1": "dbtest-run"}}
	service := newTestNeon(t, fake)
	cluster := provider.ClusterInfo{ID: "dbtest-run"}

	got, err := service.Disrupt(t.Context(), cluster, provider.Restart)
	if err != nil {
		t.Fatal(err)
	}
	if got != cluster || !slices.Equal(fake.restarted, []string{"ep-1"}) {
		t.Errorf("Disrupt = %+v, restarted = %v", got, fake.restarted)
	}
	if _, err := service.Disrupt(t.Context(), cluster, provider.Crash); err == nil {
		t.Error("Disrupt returned no error for crash")
	}
}

// newTestNeon returns a neonservice that calls fake.
func newTestNeon(t *testing.T, fake *fakeNeon) *neonservice {
	server := httptest.NewServer(fake.handler())
	t.Cleanup(server.Close)
	return &neonservice{client: server.Client(), baseURL: server.URL, region: "aws-us-west-2", pollInterval: time.Millisecond, cfg: neonConfig{apiKey: "key", orgID: "org-1"}}
}

// fakeNeon is an in-memory Neon API. Every project has one read-write
// endpoint, ep-1, on branch br-1.
type fakeNeon struct {
	mu        sync.Mutex
	projects  map[string]string // project ID to name
	polls     int               // polls an operation stays running
	fail      bool              // operations end failed
	locked    int               // 423 responses before the next request succeeds
	created   []map[string]any
	deleted   []string
	restarted []string
}

func (f *fakeNeon) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /projects", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("org_id") != "org-1" {
			http.Error(w, `{"message":"org_id is required"}`, http.StatusBadRequest)
			return
		}
		var projects []neonProject
		for id, name := range f.projects {
			if strings.Contains(name, r.URL.Query().Get("search")) {
				projects = append(projects, neonProject{ID: id, Name: name})
			}
		}
		writeJSON(w, map[string]any{"projects": projects})
	})
	mux.HandleFunc("POST /projects", func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["project"].(map[string]any)["org_id"] != "org-1" {
			http.Error(w, `{"message":"org_id is required"}`, http.StatusBadRequest)
			return
		}
		f.created = append(f.created, body)
		if f.projects == nil {
			f.projects = map[string]string{}
		}
		name := body["project"].(map[string]any)["name"].(string)
		f.projects["p-1"] = name
		writeJSON(w, map[string]any{"project": neonProject{ID: "p-1", Name: name}, "operations": []neonOperation{{ID: "op-1", Status: "running"}}})
	})
	mux.HandleFunc("GET /projects/{project}/operations/{operation}", func(w http.ResponseWriter, r *http.Request) {
		status := "finished"
		switch {
		case f.fail:
			status = "failed"
		case f.polls > 0:
			f.polls--
			status = "running"
		}
		writeJSON(w, map[string]any{"operation": neonOperation{ID: r.PathValue("operation"), Status: status}})
	})
	mux.HandleFunc("GET /projects/{project}/endpoints", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"endpoints": []neonEndpoint{{ID: "ep-1", Host: "ep-1.us-west-2.aws.neon.tech", BranchID: "br-1", Type: "read_write"}}})
	})
	mux.HandleFunc("GET /projects/{project}/branches/br-1/roles/neondb_owner/reveal_password", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"password": "generated"})
	})
	mux.HandleFunc("DELETE /projects/{project}", func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("project")
		if _, ok := f.projects[id]; !ok {
			http.Error(w, `{"message":"not found"}`, http.StatusNotFound)
			return
		}
		delete(f.projects, id)
		f.deleted = append(f.deleted, id)
		writeJSON(w, map[string]any{})
	})
	mux.HandleFunc("POST /projects/{project}/endpoints/{endpoint}/restart", func(w http.ResponseWriter, r *http.Request) {
		f.restarted = append(f.restarted, r.PathValue("endpoint"))
		writeJSON(w, map[string]any{"operations": []neonOperation{{ID: "op-2", Status: "running"}}})
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()
		if r.Header.Get("Authorization") != "Bearer key" {
			http.Error(w, `{"message":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		if f.locked > 0 {
			f.locked--
			http.Error(w, `{"message":"project is locked"}`, http.StatusLocked)
			return
		}
		mux.ServeHTTP(w, r)
	})
}

// writeJSON writes v as a JSON response.
func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}
