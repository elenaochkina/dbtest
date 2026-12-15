package pgbench

import (
	"maps"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

// folder returns a valid workload folder named shop under root, with
// workload.json replaced by definition when it is not empty.
func folder(definition string) fstest.MapFS {
	if definition == "" {
		definition = `{"description": "a shop", "scripts": [{"file": "buy.sql", "weight": 9}, {"file": "return.sql", "weight": 1}],
			"variables": {"products": 1000, "customers": 50}}`
	}
	return fstest.MapFS{
		"shop/workload.json": {Data: []byte(definition)},
		"shop/schema.sql":    {Data: []byte("CREATE TABLE products (id int);")},
		"shop/load.sql":      {Data: []byte("INSERT INTO products SELECT generate_series(1, :products);")},
		"shop/reset.sql":     {Data: []byte("SELECT 1;")},
		"shop/buy.sql":       {Data: []byte("SELECT 1;")},
		"shop/return.sql":    {Data: []byte("SELECT 1;")},
	}
}

func TestLoadWorkloadTpcbWide(t *testing.T) {
	workload, err := LoadWorkload("tpcb_wide", nil)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int{"accounts": 20000000, "branches": 5000, "tellers": 50000}
	if !maps.Equal(workload.Variables, want) || len(workload.Hash) != 64 {
		t.Fatalf("variables %v hash %q, want %v and a SHA-256", workload.Variables, workload.Hash, want)
	}
	args := workload.arguments("/tmp/w")
	wantArgs := []string{"-f", "/tmp/w/transaction.sql@1",
		"-D", "accounts=20000000", "-D", "branches=5000", "-D", "tellers=50000", "-M", "prepared"}
	if !slices.Equal(args, wantArgs) {
		t.Fatalf("arguments %v, want %v", args, wantArgs)
	}
}

func TestLoadWorkloadTpcbLike(t *testing.T) {
	workload, err := LoadWorkload("tpcb-like", map[string]int{"scale": 200})
	if err != nil {
		t.Fatal(err)
	}
	if workload.Variables["scale"] != 200 || workload.Hash != "" {
		t.Fatalf("variables %v hash %q, want scale 200 and no hash", workload.Variables, workload.Hash)
	}
	if args := workload.arguments(""); !slices.Equal(args, []string{"-b", "tpcb-like", "-M", "prepared"}) {
		t.Fatalf("arguments %v", args)
	}
}

func TestLoadWorkloadFolder(t *testing.T) {
	workload, err := loadWorkload(folder(""), "shop", map[string]int{"customers": 70})
	if err != nil {
		t.Fatal(err)
	}
	if workload.Variables["customers"] != 70 || workload.Variables["products"] != 1000 {
		t.Fatalf("variables %v, want customers overridden and products kept", workload.Variables)
	}
	args := workload.arguments("/w")
	wantArgs := []string{"-f", "/w/buy.sql@9", "-f", "/w/return.sql@1",
		"-D", "customers=70", "-D", "products=1000", "-M", "prepared"}
	if !slices.Equal(args, wantArgs) {
		t.Fatalf("arguments %v, want %v", args, wantArgs)
	}
}

func TestLoadWorkloadErrors(t *testing.T) {
	missing := folder("")
	delete(missing, "shop/reset.sql")
	for _, test := range []struct {
		name      string
		files     fstest.MapFS
		workload  string
		overrides map[string]int
		want      string
	}{
		{"unknown workload", folder(""), "school", nil, `available: [shop tpcb-like]`},
		{"path outside the folders", folder(""), "../shop", nil, "not found"},
		{"unknown variable", folder(""), "shop", map[string]int{"prodcts": 5}, `no variable "prodcts"`},
		{"variable below 1", folder(""), "shop", map[string]int{"products": 0}, "want at least 1"},
		{"missing file", missing, "shop", nil, "missing reset.sql"},
		{"weight 0", folder(`{"scripts": [{"file": "buy.sql", "weight": 0}]}`), "shop", nil, "weight 0"},
		{"no scripts", folder(`{"scripts": []}`), "shop", nil, "no scripts"},
		{"unknown field", folder(`{"script": []}`), "shop", nil, "unknown field"},
		{"bad protocol", folder(`{"scripts": [{"file": "buy.sql", "weight": 1}], "protocol": "fast"}`), "shop", nil, "protocol"},
	} {
		_, err := loadWorkload(test.files, test.workload, test.overrides)
		if err == nil || !strings.Contains(err.Error(), test.want) {
			t.Errorf("%s: error %v, want one containing %q", test.name, err, test.want)
		}
	}
}

func TestWorkloadHashFollowsFiles(t *testing.T) {
	files := folder("")
	first, err := loadWorkload(files, "shop", nil)
	if err != nil {
		t.Fatal(err)
	}
	again, _ := loadWorkload(files, "shop", nil)
	files["shop/buy.sql"] = &fstest.MapFile{Data: []byte("SELECT 2;")}
	changed, _ := loadWorkload(files, "shop", nil)
	if first.Hash != again.Hash || first.Hash == changed.Hash {
		t.Fatalf("hashes %s, %s, %s: want the first two equal and the third different", first.Hash, again.Hash, changed.Hash)
	}
}

func TestWorkloadNames(t *testing.T) {
	if names := workloadNames(folder("")); !slices.Equal(names, []string{"shop", "tpcb-like"}) {
		t.Fatalf("names = %v, want [shop tpcb-like]", names)
	}
	if names := WorkloadNames(); !slices.Contains(names, "tpcb-like") || !slices.Contains(names, "tpcb_wide") {
		t.Fatalf("names = %v, want tpcb-like and tpcb_wide", names)
	}
}
