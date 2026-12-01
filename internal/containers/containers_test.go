package containers

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"dboss/internal/res"
	"dboss/internal/supervisor"
)

type apps []supervisor.Snapshot

func (a apps) Snapshots() []supervisor.Snapshot { return a }

// fakeDocker answers the three calls measure makes from canned output.
func fakeDocker(inspect, stats string) func(context.Context, ...string) ([]byte, error) {
	return func(_ context.Context, args ...string) ([]byte, error) {
		switch args[0] {
		case "ps":
			return []byte("aaa\nbbb\nccc\n"), nil
		case "inspect":
			return []byte(inspect), nil
		case "stats":
			return []byte(stats), nil
		}
		return nil, errors.New("unexpected call " + strings.Join(args, " "))
	}
}

func shop(dir string) supervisor.Snapshot {
	return supervisor.Snapshot{
		Name: "shop",
		Dir:  dir,
		Processes: []supervisor.ProcessSnapshot{
			{Name: "web", Command: "docker compose up", State: supervisor.Running, PID: 10, Port: 5001, MemoryBytes: 30 << 20},
			{Name: "job", Command: "bin/job", State: supervisor.Running, PID: 11, Port: 5002, MemoryBytes: 20 << 20},
		},
		Resources: res.Stats{MemoryBytes: 50 << 20, CPUPercent: 1},
	}
}

func TestAddBillsContainersToTheProcessThatRunsThem(t *testing.T) {
	dir := t.TempDir()
	inspect := `[
		{"Id": "aaa", "Config": {"Labels": {"com.docker.compose.project.working_dir": "` + filepath.Join(dir, "docker") + `"}}, "NetworkSettings": {"Ports": {"5432/tcp": null}}},
		{"Id": "bbb", "Config": {"Labels": {}}, "NetworkSettings": {"Ports": {"3000/tcp": [{"HostIp": "127.0.0.1", "HostPort": "5002"}]}}},
		{"Id": "ccc", "Config": {"Labels": {"com.docker.compose.project.working_dir": "/elsewhere"}}, "NetworkSettings": {"Ports": {}}}
	]`
	stats := `{"ID":"aaa","MemUsage":"100MiB / 15.66GiB","CPUPerc":"2.50%"}
{"ID":"bbb","MemUsage":"1GiB / 15.66GiB","CPUPerc":"0.50%"}
{"ID":"ccc","MemUsage":"999MiB / 15.66GiB","CPUPerc":"9%"}
`
	module := New(apps{shop(dir)})
	module.docker = fakeDocker(inspect, stats)
	module.runOnce(context.Background())

	snapshot := shop(dir)
	module.Add(&snapshot)
	if got := snapshot.Processes[0].MemoryBytes; got != 130<<20 {
		t.Fatalf("web memory = %d, want the CLI plus its compose container (130 MiB)", got)
	}
	if got := snapshot.Processes[1].MemoryBytes; got != 20<<20+1<<30 {
		t.Fatalf("job memory = %d, want the process plus the container on its PORT", got)
	}
	if got := snapshot.Resources.MemoryBytes; got != 50<<20+100<<20+1<<30 {
		t.Fatalf("app memory = %d, the unrelated container must not count", got)
	}
	if got := snapshot.Resources.CPUPercent; got != 4 {
		t.Fatalf("app cpu = %v, want 4", got)
	}
}

func TestAddBillsTheAppWhenSeveralProcessesRunDocker(t *testing.T) {
	dir := t.TempDir()
	module := New(nil)
	snapshot := shop(dir)
	snapshot.Processes[1].Command = "docker compose up worker"
	owners := match([]supervisor.Snapshot{snapshot}, []container{{ID: "aaa", ComposeDir: dir}})
	if owners["aaa"] != (owner{app: "shop"}) {
		t.Fatalf("owner = %+v, want the app with no process", owners["aaa"])
	}
	module.usage = map[string]map[string]Usage{"shop": {"": {MemoryBytes: 1 << 30}}}
	module.Add(&snapshot)
	if snapshot.Processes[0].MemoryBytes != 30<<20 || snapshot.Resources.MemoryBytes != 50<<20+1<<30 {
		t.Fatalf("processes = %+v, total = %d", snapshot.Processes, snapshot.Resources.MemoryBytes)
	}
}

func TestAddSkipsARestartedProcess(t *testing.T) {
	module := New(nil)
	module.usage = map[string]map[string]Usage{"shop": {"web": {PID: 9, MemoryBytes: 1 << 30}}}
	snapshot := shop(t.TempDir())
	module.Add(&snapshot)
	if snapshot.Processes[0].MemoryBytes != 30<<20 || snapshot.Resources.MemoryBytes != 50<<20 {
		t.Fatal("usage measured for an earlier pid must not be credited to its replacement")
	}
}

func TestMeasureWithoutDockerIsEmpty(t *testing.T) {
	module := New(apps{shop(t.TempDir())})
	module.docker = func(context.Context, ...string) ([]byte, error) { return nil, errors.New("not found") }
	if usage := module.measure(context.Background()); usage != nil {
		t.Fatalf("usage = %v, want nothing", usage)
	}
}

func TestParseSize(t *testing.T) {
	for value, want := range map[string]int64{
		"27.25MiB ": 28573696,
		"1GiB":      1 << 30,
		"512KiB":    512 << 10,
		"0B":        0,
		"1.5kB":     1500,
		"n/a":       0,
	} {
		if got := parseSize(value); got != want {
			t.Errorf("parseSize(%q) = %d, want %d", value, got, want)
		}
	}
}
