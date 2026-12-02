// Package containers adds Docker containers to the app processes that run them. A container is
// never in the process group or cgroup of the `docker compose up` that started it (it lives in
// the Docker VM on macOS and under containerd on Linux), so the resource backends only see the
// CLI. This module asks Docker for the rest on a timer and answers from its cache, since `docker
// stats` takes a second and snapshots are read on every console poll.
package containers

import (
	"context"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"dboss/internal/module"
	"dboss/internal/supervisor"
)

const (
	interval = 10 * time.Second
	// timeout bounds each docker call, so a hung daemon never stalls the loop.
	timeout = 15 * time.Second
	// composeDirLabel is the folder compose ran in, which ties a container to an app.
	composeDirLabel = "com.docker.compose.project.working_dir"
)

// Snapshotter lists the apps whose processes may run containers.
type Snapshotter interface {
	Snapshots() []supervisor.Snapshot
}

// Usage is what the containers matched to one process use. PID is the process they were matched
// to, so a restarted process never inherits the previous one's numbers.
type Usage struct {
	PID         int
	MemoryBytes int64
	CPUPercent  float64
}

// Module matches running containers to app processes and caches their usage.
type Module struct {
	apps Snapshotter
	// docker runs the docker CLI and ps lists `pgid comm` of every process; the test seams.
	docker func(ctx context.Context, args ...string) ([]byte, error)
	ps     func(ctx context.Context) ([]byte, error)
	loop   module.Ticker
	mu     sync.RWMutex
	// usage maps app -> process instance -> usage. The "" instance holds containers of the app
	// that no single process can claim; they count toward the app total only.
	usage map[string]map[string]Usage
}

func New(apps Snapshotter) *Module {
	return &Module{apps: apps, docker: runDocker, ps: runPS, usage: map[string]map[string]Usage{}}
}

func (m *Module) Name() string { return "containers" }

func (m *Module) Start(ctx context.Context) error {
	m.loop.Run(ctx, interval, true, m.runOnce)
	return nil
}

func (m *Module) Close() error { return m.loop.Close() }

// Add folds the cached container usage into a snapshot: each matched process gets its containers'
// memory, and the app total gets memory and CPU. Only processes still running under the matched
// pid are credited.
func (m *Module) Add(snapshot *supervisor.Snapshot) {
	m.mu.RLock()
	usage := m.usage[snapshot.Name]
	m.mu.RUnlock()
	if len(usage) == 0 {
		return
	}
	running := false
	for i := range snapshot.Processes {
		process := &snapshot.Processes[i]
		if process.State != supervisor.Running {
			continue
		}
		running = true
		if found, ok := usage[process.Name]; ok && found.PID == process.PID {
			process.MemoryBytes += found.MemoryBytes
			snapshot.Resources.MemoryBytes += found.MemoryBytes
			snapshot.Resources.CPUPercent += found.CPUPercent
		}
	}
	if found, ok := usage[""]; ok && running {
		snapshot.Resources.MemoryBytes += found.MemoryBytes
		snapshot.Resources.CPUPercent += found.CPUPercent
	}
}

// runOnce replaces the cache with one fresh pass. Any docker failure (no CLI, daemon down, no
// permission on the socket) leaves the cache empty, which is what a box without Docker reports.
func (m *Module) runOnce(ctx context.Context) {
	usage := m.measure(ctx)
	m.mu.Lock()
	m.usage = usage
	m.mu.Unlock()
}

func (m *Module) measure(ctx context.Context) map[string]map[string]Usage {
	snapshots := m.apps.Snapshots()
	if !anyRunning(snapshots) {
		return nil
	}
	ids, err := m.call(ctx, "ps", "--quiet", "--no-trunc")
	if err != nil {
		return nil
	}
	list := strings.Fields(string(ids))
	if len(list) == 0 {
		return nil
	}
	inspected, err := m.call(ctx, append([]string{"inspect"}, list...)...)
	if err != nil {
		return nil
	}
	containers, err := parseInspect(inspected)
	if err != nil {
		return nil
	}
	// Every dboss child leads its own process group, so a process runs docker when its group does.
	var groups map[int]bool
	if listing, err := m.ps(ctx); err == nil {
		groups = dockerGroups(listing)
	}
	owners := match(snapshots, containers, groups)
	if len(owners) == 0 {
		return nil
	}
	args := []string{"stats", "--no-stream", "--no-trunc", "--format", "{{json .}}"}
	for id := range owners {
		args = append(args, id)
	}
	// A container that stopped since the inspect fails the call but the others still print.
	output, _ := m.call(ctx, args...)
	result := map[string]map[string]Usage{}
	for id, stats := range parseStats(output) {
		owner, ok := owners[id]
		if !ok {
			continue
		}
		if result[owner.app] == nil {
			result[owner.app] = map[string]Usage{}
		}
		usage := result[owner.app][owner.process]
		usage.PID = owner.pid
		usage.MemoryBytes += stats.MemoryBytes
		usage.CPUPercent += stats.CPUPercent
		result[owner.app][owner.process] = usage
	}
	return result
}

func (m *Module) call(ctx context.Context, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return m.docker(ctx, args...)
}

func runDocker(ctx context.Context, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, "docker", args...).Output()
}

func runPS(ctx context.Context) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return exec.CommandContext(ctx, "ps", "-A", "-o", "pgid=,comm=").Output()
}

// dockerGroups reads `pgid comm` rows and returns the groups running a docker client: the CLI
// (`docker`, Docker Desktop's `com.docker.cli`) or one of its plugins (`docker-compose`). macOS
// prints comm as a full path.
func dockerGroups(output []byte) map[int]bool {
	groups := map[int]bool{}
	for _, line := range strings.Split(string(output), "\n") {
		group, comm, ok := strings.Cut(strings.TrimSpace(line), " ")
		if !ok {
			continue
		}
		name := filepath.Base(strings.TrimSpace(comm))
		if name != "docker" && name != "com.docker.cli" && !strings.HasPrefix(name, "docker-") {
			continue
		}
		if pgid, err := strconv.Atoi(group); err == nil {
			groups[pgid] = true
		}
	}
	return groups
}

func anyRunning(snapshots []supervisor.Snapshot) bool {
	for _, snapshot := range snapshots {
		for _, process := range snapshot.Processes {
			if process.State == supervisor.Running {
				return true
			}
		}
	}
	return false
}

// container is the part of `docker inspect` the matching needs. Dirs are the host folders tied to
// it: the compose project folder and the source of every bind mount.
type container struct {
	ID    string
	Dirs  []string
	Ports []int
}

func parseInspect(output []byte) ([]container, error) {
	var raw []struct {
		ID     string `json:"Id"`
		Config struct {
			Labels map[string]string `json:"Labels"`
		} `json:"Config"`
		Mounts []struct {
			Type   string `json:"Type"`
			Source string `json:"Source"`
		} `json:"Mounts"`
		NetworkSettings struct {
			Ports map[string][]struct {
				HostPort string `json:"HostPort"`
			} `json:"Ports"`
		} `json:"NetworkSettings"`
	}
	if err := json.Unmarshal(output, &raw); err != nil {
		return nil, err
	}
	containers := make([]container, 0, len(raw))
	for _, entry := range raw {
		item := container{ID: entry.ID}
		if dir := entry.Config.Labels[composeDirLabel]; dir != "" {
			item.Dirs = append(item.Dirs, dir)
		}
		for _, mount := range entry.Mounts {
			if mount.Type == "bind" && mount.Source != "" {
				item.Dirs = append(item.Dirs, mount.Source)
			}
		}
		for _, bindings := range entry.NetworkSettings.Ports {
			for _, binding := range bindings {
				if port, err := strconv.Atoi(binding.HostPort); err == nil {
					item.Ports = append(item.Ports, port)
				}
			}
		}
		containers = append(containers, item)
	}
	return containers, nil
}

// owner is the process a container is billed to; an empty process bills the app only.
type owner struct {
	app     string
	process string
	pid     int
}

// match bills each container to one process. A container publishing a running process's PORT
// belongs to that process (`docker run -p 127.0.0.1:$PORT:...`, a compose web service). A
// container whose compose project folder or a bind mount is inside an app folder belongs to that
// app: to its one running process whose process group runs a docker client (dockerGroups), or to
// the app total when there is not exactly one.
func match(snapshots []supervisor.Snapshot, containers []container, dockerGroups map[int]bool) map[string]owner {
	ports := map[int]owner{}
	type appDir struct {
		name   string
		dir    string
		docker []owner
	}
	var dirs []appDir
	for _, snapshot := range snapshots {
		entry := appDir{name: snapshot.Name, dir: snapshot.Dir}
		for _, process := range snapshot.Processes {
			if process.State != supervisor.Running {
				continue
			}
			found := owner{app: snapshot.Name, process: process.Name, pid: process.PID}
			if process.Port > 0 {
				ports[process.Port] = found
			}
			if dockerGroups[process.PID] {
				entry.docker = append(entry.docker, found)
			}
		}
		dirs = append(dirs, entry)
	}
	owners := map[string]owner{}
	for _, item := range containers {
		if found, ok := portOwner(ports, item.Ports); ok {
			owners[item.ID] = found
			continue
		}
		for _, app := range dirs {
			if !insideAny(app.dir, item.Dirs) {
				continue
			}
			if len(app.docker) == 1 {
				owners[item.ID] = app.docker[0]
			} else {
				owners[item.ID] = owner{app: app.name}
			}
			break
		}
	}
	return owners
}

func insideAny(root string, paths []string) bool {
	for _, path := range paths {
		if inside(root, path) {
			return true
		}
	}
	return false
}

func portOwner(ports map[int]owner, published []int) (owner, bool) {
	for _, port := range published {
		if found, ok := ports[port]; ok {
			return found, true
		}
	}
	return owner{}, false
}

// inside reports whether path is root or below it, written as given or after following symlinks
// (a compose folder reached through a link). A path missing on this box, as with a remote Docker
// context, still matches as written.
func inside(root, path string) bool {
	if root == "" || path == "" {
		return false
	}
	if within(filepath.Clean(root), filepath.Clean(path)) {
		return true
	}
	realRoot, rootErr := filepath.EvalSymlinks(root)
	realPath, pathErr := filepath.EvalSymlinks(path)
	return rootErr == nil && pathErr == nil && within(realRoot, realPath)
}

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, "../")
}

// stats is one container's line of `docker stats`.
type stats struct {
	MemoryBytes int64
	CPUPercent  float64
}

func parseStats(output []byte) map[string]stats {
	result := map[string]stats{}
	for _, line := range strings.Split(string(output), "\n") {
		var row struct {
			ID       string `json:"ID"`
			MemUsage string `json:"MemUsage"`
			CPUPerc  string `json:"CPUPerc"`
		}
		if json.Unmarshal([]byte(line), &row) != nil || row.ID == "" {
			continue
		}
		used, _, _ := strings.Cut(row.MemUsage, "/")
		cpu, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(row.CPUPerc), "%"), 64)
		result[row.ID] = stats{MemoryBytes: parseSize(used), CPUPercent: cpu}
	}
	return result
}

// sizeUnits are the suffixes docker prints: binary for memory, decimal for I/O.
var sizeUnits = []struct {
	suffix string
	factor float64
}{
	{"KiB", 1 << 10}, {"MiB", 1 << 20}, {"GiB", 1 << 30}, {"TiB", 1 << 40},
	{"kB", 1e3}, {"MB", 1e6}, {"GB", 1e9}, {"TB", 1e12},
	{"B", 1},
}

// parseSize reads a docker size like "27.25MiB"; anything else is 0.
func parseSize(value string) int64 {
	value = strings.TrimSpace(value)
	for _, unit := range sizeUnits {
		if number, ok := strings.CutSuffix(value, unit.suffix); ok {
			parsed, err := strconv.ParseFloat(strings.TrimSpace(number), 64)
			if err != nil {
				return 0
			}
			return int64(parsed * unit.factor)
		}
	}
	return 0
}
