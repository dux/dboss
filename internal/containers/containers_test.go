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
			return []byte("aaa\nbbb\nccc\nddd\n"), nil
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
			{Name: "web", Command: "bin/start.sh", State: supervisor.Running, PID: 10, Port: 5001, MemoryBytes: 30 << 20},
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
		{"Id": "ccc", "Config": {"Labels": {"com.docker.compose.project.working_dir": "/elsewhere"}}, "Mounts": [{"Type": "bind", "Source": "/srv/shared"}], "NetworkSettings": {"Ports": {}}},
		{"Id": "ddd", "Config": {"Labels": {}}, "Mounts": [{"Type": "volume", "Source": "/var/lib/docker/volumes/x"}, {"Type": "bind", "Source": "` + filepath.Join(dir, "data") + `"}], "NetworkSettings": {"Ports": {}}}
	]`
	stats := `{"ID":"aaa","MemUsage":"100MiB / 15.66GiB","CPUPerc":"2.50%"}
{"ID":"bbb","MemUsage":"1GiB / 15.66GiB","CPUPerc":"0.50%"}
{"ID":"ccc","MemUsage":"999MiB / 15.66GiB","CPUPerc":"9%"}
{"ID":"ddd","MemUsage":"50MiB / 15.66GiB","CPUPerc":"1%"}
`
	module := New(apps{shop(dir)})
	module.docker = fakeDocker(inspect, stats)
	// web's wrapper script runs the docker CLI in its group; job runs no docker client.
	module.ps = func(context.Context) ([]byte, error) {
		return []byte("   10 /bin/sh\n   10 /usr/local/bin/docker\n   11 ruby\n   99 docker-compose\n"), nil
	}
	module.runOnce(context.Background())

	snapshot := shop(dir)
	module.Add(&snapshot)
	if got := snapshot.Processes[0].MemoryBytes; got != 180<<20 {
		t.Fatalf("web memory = %d, want the CLI plus its compose and bind-mount containers (180 MiB)", got)
	}
	if got := snapshot.Processes[1].MemoryBytes; got != 20<<20+1<<30 {
		t.Fatalf("job memory = %d, want the process plus the container on its PORT", got)
	}
	if got := snapshot.Resources.MemoryBytes; got != 50<<20+150<<20+1<<30 {
		t.Fatalf("app memory = %d, the unrelated container must not count", got)
	}
	if got := snapshot.Resources.CPUPercent; got != 5 {
		t.Fatalf("app cpu = %v, want 5", got)
	}
}

func TestAddBillsTheAppWhenSeveralProcessesRunDocker(t *testing.T) {
	dir := t.TempDir()
	module := New(nil)
	snapshot := shop(dir)
	owners := match([]supervisor.Snapshot{snapshot}, []container{{ID: "aaa", Dirs: []string{dir}}}, map[int]bool{10: true, 11: true})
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
