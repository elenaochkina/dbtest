package pgbench

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
)

//go:embed workloads
var embedded embed.FS

type Workload struct {
	Name        string
	Description string
	// a workload's settings such as number of rows in its tables.
	// Values can be changed. No new variables can be added.
	Variables map[string]int
	//make sure that the same content is tested.
	Hash     string
	scripts  []script
	protocol string
	files    fs.FS // nil for tpcb-like
}

// script is one transaction file and how often pgbench picks it.
type script struct {
	File   string `json:"file"`
	Weight int    `json:"weight"`
}

// workloadJSON is the contents of a folder's workload.json.
type workloadJSON struct {
	Description string         `json:"description"`
	Scripts     []script       `json:"scripts"`
	Variables   map[string]int `json:"variables"`
	Protocol    string         `json:"protocol"`
}

// LoadWorkload returns the named workload with overrides applied to its variables.
func LoadWorkload(name string, overrides map[string]int) (Workload, error) {
	root, err := fs.Sub(embedded, "workloads")
	if err != nil {
		return Workload{}, err
	}
	return loadWorkload(root, name, overrides)
}

func loadWorkload(root fs.FS, name string, overrides map[string]int) (Workload, error) {
	var workload Workload
	if name == "tpcb-like" {
		workload = Workload{
			Name:        name,
			Description: "pgbench's built-in TPC-B-like script",
			Variables:   map[string]int{"scale": 1},
			protocol:    "prepared",
		}
	} else {
		var err error
		if workload, err = loadFolder(root, name); err != nil {
			return Workload{}, err
		}
	}
	for variable, value := range overrides {
		if _, ok := workload.Variables[variable]; !ok {
			return Workload{}, fmt.Errorf("workload %s has no variable %q; its variables are %v",
				name, variable, slices.Sorted(maps.Keys(workload.Variables)))
		}
		workload.Variables[variable] = value
	}
	for _, variable := range slices.Sorted(maps.Keys(workload.Variables)) {
		if workload.Variables[variable] < 1 {
			return Workload{}, fmt.Errorf("workload %s: variable %s is %d, want at least 1",
				name, variable, workload.Variables[variable])
		}
	}
	return workload, nil
}

// loadFolder reads and checks the workload folder name under root.
func loadFolder(root fs.FS, name string) (Workload, error) {
	if !fs.ValidPath(name) || name == "." {
		return Workload{}, unknownWorkload(root, name)
	}
	files, err := fs.Sub(root, name)
	if err != nil {
		return Workload{}, err
	}
	data, err := fs.ReadFile(files, "workload.json")
	if errors.Is(err, fs.ErrNotExist) {
		return Workload{}, unknownWorkload(root, name)
	}
	if err != nil {
		return Workload{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	var workloadJSON workloadJSON
	if err := decoder.Decode(&workloadJSON); err != nil {
		return Workload{}, fmt.Errorf("workload %s: workload.json: %w", name, err)
	}

	if len(workloadJSON.Scripts) == 0 {
		return Workload{}, fmt.Errorf("workload %s: workload.json lists no scripts", name)
	}
	required := []string{"schema.sql", "load.sql", "reset.sql"}
	for _, s := range workloadJSON.Scripts {
		if s.Weight < 1 {
			return Workload{}, fmt.Errorf("workload %s: script %s has weight %d, want at least 1", name, s.File, s.Weight)
		}
		required = append(required, s.File)
	}
	for _, file := range required {
		if info, err := fs.Stat(files, file); err != nil || !info.Mode().IsRegular() {
			return Workload{}, fmt.Errorf("workload %s: missing %s", name, file)
		}
	}
	if workloadJSON.Protocol == "" {
		workloadJSON.Protocol = "prepared"
	}
	if !slices.Contains([]string{"simple", "extended", "prepared"}, workloadJSON.Protocol) {
		return Workload{}, fmt.Errorf("workload %s: protocol %q, want simple, extended or prepared", name, workloadJSON.Protocol)
	}
	if workloadJSON.Variables == nil {
		workloadJSON.Variables = map[string]int{}
	}

	hash, err := hashFiles(files)
	if err != nil {
		return Workload{}, fmt.Errorf("workload %s: %w", name, err)
	}
	return Workload{
		Name:        name,
		Description: workloadJSON.Description,
		Variables:   workloadJSON.Variables,
		Hash:        hash,
		scripts:     workloadJSON.Scripts,
		protocol:    workloadJSON.Protocol,
		files:       files,
	}, nil
}

// WorkloadNames returns tpcb-like and the embedded workload folders, sorted.
func WorkloadNames() []string {
	root, err := fs.Sub(embedded, "workloads")
	if err != nil {
		return []string{"tpcb-like"}
	}
	return workloadNames(root)
}

// workloadNames returns tpcb-like and the folders under root that hold a
// workload.json, sorted.
func workloadNames(root fs.FS) []string {
	names := []string{"tpcb-like"}
	_ = fs.WalkDir(root, ".", func(file string, entry fs.DirEntry, err error) error {
		if err == nil && path.Base(file) == "workload.json" {
			names = append(names, path.Dir(file))
		}
		return nil
	})
	slices.Sort(names)
	return names
}

// unknownWorkload returns an error that lists the workloads under root.
func unknownWorkload(root fs.FS, name string) error {
	return fmt.Errorf("workload %q not found; available: %v", name, workloadNames(root))
}

// hashFiles returns the SHA-256 of every file's path and contents, in path order.
func hashFiles(files fs.FS) (string, error) {
	hash := sha256.New()
	err := fs.WalkDir(files, ".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := fs.ReadFile(files, file)
		if err != nil {
			return err
		}
		fmt.Fprintf(hash, "%s\x00%d\x00", file, len(data))
		hash.Write(data)
		return nil
	})
	if err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

// writeFiles copies the folder's files into a new temporary directory, which
// the caller removes. It returns "" for tpcb-like.
func (w Workload) writeFiles() (string, error) {
	if w.files == nil {
		return "", nil
	}
	dir, err := os.MkdirTemp("", "pgbench-workload-")
	if err != nil {
		return "", err
	}
	if err := os.CopyFS(dir, w.files); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

// arguments returns the pgbench arguments that select the workload's scripts,
// variables and protocol. dir holds the folder's files.
func (w Workload) arguments(dir string) []string {
	if w.files == nil {
		return []string{"-b", "tpcb-like", "-M", w.protocol}
	}
	var args []string
	for _, s := range w.scripts {
		args = append(args, "-f", fmt.Sprintf("%s@%d", filepath.Join(dir, s.File), s.Weight))
	}
	for _, variable := range slices.Sorted(maps.Keys(w.Variables)) {
		args = append(args, "-D", fmt.Sprintf("%s=%d", variable, w.Variables[variable]))
	}
	return append(args, "-M", w.protocol)
}

// psql runs files from dir against dsn in one transaction with the workload's
// variables set, stopping at the first error.
func (w Workload) psql(ctx context.Context, dsn, dir string, files ...string) error {
	args := []string{"-X", "-q", "-v", "ON_ERROR_STOP=1", "-1"}
	for _, variable := range slices.Sorted(maps.Keys(w.Variables)) {
		args = append(args, "-v", fmt.Sprintf("%s=%d", variable, w.Variables[variable]))
	}
	for _, file := range files {
		args = append(args, "-f", filepath.Join(dir, file))
	}
	args = append(args, "-d", dsn)
	out, err := exec.CommandContext(ctx, "psql", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("psql %v: %w\n%s", files, err, out)
	}
	return nil
}
