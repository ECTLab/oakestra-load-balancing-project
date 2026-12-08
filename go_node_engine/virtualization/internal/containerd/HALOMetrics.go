package containerd

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"go_node_engine/balancing"
	"go_node_engine/logger"
	"go_node_engine/model"
	"go_node_engine/util/taskid"
	"io"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	ctd "github.com/containerd/containerd"
	"github.com/opencontainers/runtime-spec/specs-go"
)

// One admission owner covers aliases of the same containerd runtime, including
// accepted deployments still pulling an image. Existing SLA/DB fields stay intact.
var haloAdmission = struct {
	sync.Mutex
	cores map[string]int
}{cores: make(map[string]int)}

// haloObservationPath reads the opt-in from the existing service environment.
func haloObservationPath(environment []string) string {
	path := ""
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "HALO_OBSERVATIONS_PATH="); ok {
			path = value // OCI environment merging keeps the last value.
		}
	}
	return path
}

// reserveHALO reserves the existing service.Vcpus allocation before an image
// pull starts, so concurrent deployments cannot each claim the same free cores.
func (r *ContainerRuntime) reserveHALO(service model.Service) error {
	filename := haloObservationPath(service.Env)
	if filename == "" {
		return nil
	}
	if !strings.HasPrefix(filename, "/run/halo/") || filepath.Clean(filename) != filename {
		return errors.New("HALO provider must be a clean path under /run/halo/")
	}
	if service.Vcpus <= 0 {
		return errors.New("HALO requires a positive integer vcpus allocation")
	}
	if r.containerClient == nil {
		return errors.New("containerd is unavailable")
	}
	key := taskid.Generate(service.Sname, service.Instance)
	haloAdmission.Lock()
	defer haloAdmission.Unlock()
	if _, exists := haloAdmission.cores[key]; exists {
		return errors.New("HALO deployment already reserved")
	}
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	used, err := r.committedHALOCores(ctx)
	if err != nil {
		return err
	}
	// Keep one host core outside application reservations for the control plane.
	budget, err := haloHostBudget()
	if err != nil {
		return err
	}
	if budget <= 0 || used+float64(service.Vcpus) > budget {
		return fmt.Errorf("HALO CPU admission: %.2f cores used, %d requested, %.2f allocatable", used, service.Vcpus, budget)
	}
	haloAdmission.cores[key] = service.Vcpus
	return nil
}

// releaseHALO removes a reservation when deployment fails or its task exits.
func (r *ContainerRuntime) releaseHALO(service model.Service) {
	if haloObservationPath(service.Env) == "" {
		return
	}
	haloAdmission.Lock()
	defer haloAdmission.Unlock()
	delete(haloAdmission.cores, taskid.Generate(service.Sname, service.Instance))
}

// committedHALOCores is called under haloAdmission. Unbounded legacy containers
// prevent a verified HALO allocation; their existing deployment behavior is kept.
func (r *ContainerRuntime) committedHALOCores(ctx context.Context) (float64, error) {
	containers, err := r.containerClient.Containers(ctx)
	if err != nil {
		return 0, err
	}
	total := 0.0
	seen := make(map[string]bool)
	for _, container := range containers {
		info, err := container.Info(ctx)
		if err != nil {
			return 0, err
		}
		key := info.Labels[TASK_ID_LABEL]
		spec, err := container.Spec(ctx)
		if err != nil {
			return 0, err
		}
		cores, err := specQuota(spec)
		if err != nil {
			return 0, err
		}
		total += cores
		seen[key] = true
	}
	for key, cores := range haloAdmission.cores {
		if !seen[key] {
			total += float64(cores)
		}
	}
	return total, nil
}

// specQuota converts an enforced OCI CPU quota/period into allocated cores.
func specQuota(spec *specs.Spec) (float64, error) {
	if spec == nil || spec.Linux == nil || spec.Linux.Resources == nil || spec.Linux.Resources.CPU == nil {
		return 0, errors.New("container has no verified CPU quota")
	}
	cpu := spec.Linux.Resources.CPU
	if cpu.Quota == nil || cpu.Period == nil || *cpu.Quota <= 0 || *cpu.Period == 0 {
		return 0, errors.New("unbounded container CPU quota")
	}
	return float64(*cpu.Quota) / float64(*cpu.Period), nil
}

// ReadHALOSnapshot implements only cgroup-v2 container measurements. A VM,
// cgroup-v1 host or missing provider is unavailable, never host-CPU substitution.
func (r *ContainerRuntime) ReadHALOSnapshot() ([]balancing.HALOResourceSnapshot, error) {
	if r.containerClient == nil {
		return nil, errors.New("containerd unavailable")
	}
	ctx, cancel := context.WithTimeout(r.ctx, 3*time.Second)
	defer cancel()
	containers, err := r.containerClient.Containers(ctx)
	if err != nil {
		return nil, err
	}
	haloAdmission.Lock()
	used, budgetErr := r.committedHALOCores(ctx)
	admitted := make(map[string]int, len(haloAdmission.cores))
	for key, cores := range haloAdmission.cores {
		admitted[key] = cores
	}
	haloAdmission.Unlock()
	budget, hostBudgetErr := haloHostBudget()
	allocationOK := budgetErr == nil && hostBudgetErr == nil && used <= budget
	result := make([]balancing.HALOResourceSnapshot, 0)
	for _, container := range containers {
		snapshot, enabled, readErr := readHALOContainer(ctx, container, admitted, allocationOK, used)
		if !enabled {
			continue
		}
		if readErr != nil {
			logger.WarnLogger().Printf("HALO measurement unavailable for %s: %v", container.ID(), readErr)
			continue
		}
		result = append(result, snapshot)
	}
	return result, nil
}

// readHALOContainer joins one running task's CPU usage, allocation and provider.
func readHALOContainer(ctx context.Context, container ctd.Container, admitted map[string]int,
	allocationOK bool, totalAllocated float64) (balancing.HALOResourceSnapshot, bool, error) {
	var result balancing.HALOResourceSnapshot
	spec, err := container.Spec(ctx)
	if err != nil {
		return result, false, err
	}
	if spec == nil || spec.Process == nil {
		return result, false, nil
	}
	providerPath := haloObservationPath(spec.Process.Env)
	if providerPath == "" {
		return result, false, nil
	}
	info, err := container.Info(ctx)
	if err != nil {
		return result, true, err
	}
	key := info.Labels[TASK_ID_LABEL]
	cores, err := specQuota(spec)
	if err != nil {
		return result, true, err
	}
	task, err := container.Task(ctx, nil)
	if err != nil {
		return result, true, err
	}
	status, err := task.Status(ctx)
	if err != nil || status.Status != ctd.Running {
		return result, true, errors.New("container task is not running")
	}
	cpu, effective, revision, err := readHALOCgroup(int(task.Pid()), totalAllocated)
	if err != nil {
		return result, true, err
	}
	provider, err := readHALOProvider(int(task.Pid()), providerPath)
	if err != nil {
		return result, true, err
	}
	allocationID := sha256.Sum256([]byte(container.ID() + "/" + info.CreatedAt.String() + "/" + revision))
	result = balancing.HALOResourceSnapshot{Service: taskid.ExtractServiceName(key), Instance: taskid.ExtractInstanceNumber(key),
		Revision: hex.EncodeToString(allocationID[:]) + "/" + provider.Epoch, CPUSeconds: cpu,
		AllocatedCores: effective, AllocationValid: allocationOK && admitted[key] > 0 &&
			math.Abs(cores-effective) < 1e-6 && math.Abs(float64(admitted[key])-effective) < 1e-6,
		CapturedAt: time.Now(), Provider: provider}
	return result, true, nil
}

// readHALOProvider first anchors the container root, then the provider directory.
// A provider-file symlink cannot leave /run/halo. The app writes by atomic rename.
func readHALOProvider(pid int, filename string) (balancing.HALOProviderSnapshot, error) {
	var result balancing.HALOProviderSnapshot
	if !strings.HasPrefix(filename, "/run/halo/") || filepath.Clean(filename) != filename {
		return result, errors.New("provider must be a clean path under /run/halo/")
	}
	root, err := os.OpenRoot(fmt.Sprintf("/proc/%d/root", pid))
	if err != nil {
		return result, err
	}
	defer root.Close()
	providerRoot, err := root.OpenRoot("run/halo")
	if err != nil {
		return result, err
	}
	defer providerRoot.Close()
	file, err := providerRoot.Open(strings.TrimPrefix(filename, "/run/halo/"))
	if err != nil {
		return result, err
	}
	defer file.Close()
	payload, err := io.ReadAll(io.LimitReader(file, 1024*1024+1))
	if err != nil {
		return result, err
	}
	if len(payload) > 1024*1024 {
		return result, errors.New("provider exceeds one MiB")
	}
	return decodeHALOProvider(payload, float64(time.Now().UnixNano())/1e9)
}

// decodeHALOProvider checks explicit counter presence, types and freshness before
// the collector may establish a baseline from this application's observations.
func decodeHALOProvider(payload []byte, now float64) (balancing.HALOProviderSnapshot, error) {
	var result balancing.HALOProviderSnapshot
	// Presence matters: an omitted counter must not become a measured zero.
	var object map[string]json.RawMessage
	if err := json.Unmarshal(payload, &object); err != nil {
		return result, err
	}
	if err := requireHALOFields(object, "schema", "epoch", "observed_at", "ready", "processed", "arrivals", "sources"); err != nil {
		return result, err
	}
	var sources []map[string]json.RawMessage
	if err := json.Unmarshal(object["sources"], &sources); err != nil {
		return result, err
	}
	for _, source := range sources {
		if err := requireHALOFields(source, "service", "service_ip", "source_ip", "attempts_started", "succeeded", "failed",
			"open", "duration_seconds", "path_coverage_complete", "outcomes"); err != nil {
			return result, err
		}
		if supported, exists := source["path_outcomes_supported"]; exists && bytes.Equal(bytes.TrimSpace(supported), []byte("true")) {
			if err := requireHALOFields(source, "unattributed_completed"); err != nil {
				return result, err
			}
		}
		// A missing terminal count is unknown, not a measured zero failure count.
		var outcomes []map[string]json.RawMessage
		if err := json.Unmarshal(source["outcomes"], &outcomes); err != nil {
			return result, err
		}
		for _, outcome := range outcomes {
			if err := requireHALOFields(outcome, "succeeded", "failed"); err != nil {
				return result, err
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return result, err
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		return result, errors.New("provider contains trailing JSON")
	}
	if result.Schema != 1 || result.Epoch == "" || len(result.Epoch) > 128 ||
		math.IsNaN(result.ObservedAt) || math.IsInf(result.ObservedAt, 0) ||
		result.ObservedAt > now+.1 || now-result.ObservedAt > .25 || len(result.Sources) > 4096 {
		return result, errors.New("provider snapshot is invalid or older than 250ms")
	}
	// Queue time and its start-count denominator describe the same requests.
	// Both must be supplied together; no queue instrumentation is also valid.
	if (result.ServiceStarts == nil) != (result.QueueWaitSeconds == nil) {
		return result, errors.New("queue start count and wait seconds must be supplied together")
	}
	if result.QueueWaitSeconds != nil && (*result.QueueWaitSeconds < 0 ||
		math.IsNaN(*result.QueueWaitSeconds) || math.IsInf(*result.QueueWaitSeconds, 0)) {
		return result, errors.New("queue wait seconds must be finite and nonnegative")
	}
	return result, nil
}

// requireHALOFields distinguishes omitted/null counters from measured zero.
func requireHALOFields(object map[string]json.RawMessage, names ...string) error {
	for _, name := range names {
		value, exists := object[name]
		if !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("provider is missing explicit %s", name)
		}
	}
	return nil
}

// readHALOCgroup returns cumulative CPU seconds, effective cores and a limit
// revision. Ancestor limits must cover the aggregate admitted application load.
func readHALOCgroup(pid int, totalAllocated float64) (float64, float64, string, error) {
	content, err := os.ReadFile(fmt.Sprintf("/proc/%d/cgroup", pid))
	if err != nil {
		return 0, 0, "", err
	}
	group := ""
	for _, line := range strings.Split(string(content), "\n") {
		if value, ok := strings.CutPrefix(line, "0::/"); ok {
			group = value
			break
		}
	}
	if group == "" {
		return 0, 0, "", errors.New("HALO requires a cgroup-v2 container")
	}
	root, err := os.OpenRoot("/sys/fs/cgroup")
	if err != nil {
		return 0, 0, "", err
	}
	defer root.Close()
	file, err := root.Open(filepath.Join(group, "cpu.stat"))
	if err != nil {
		return 0, 0, "", err
	}
	var usage uint64
	found := false
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		parts := strings.Fields(scanner.Text())
		if len(parts) == 2 && parts[0] == "usage_usec" {
			usage, err = strconv.ParseUint(parts[1], 10, 64)
			found = err == nil
		}
	}
	scanErr := scanner.Err()
	file.Close()
	if !found || scanErr != nil {
		return 0, 0, "", errors.New("missing whole-cgroup CPU counter")
	}
	effective := math.Inf(1)
	revision := strings.Builder{}
	for current := group; ; current = filepath.Dir(current) {
		data, readErr := readRootFile(root, filepath.Join(current, "cpu.max"))
		if current == "." && os.IsNotExist(readErr) {
			data, readErr = []byte("max 100000"), nil // No quota file at the cgroup root.
		}
		if readErr != nil {
			return 0, 0, "", readErr
		}
		revision.WriteString(current + "=" + strings.TrimSpace(string(data)) + ";")
		limit, parseErr := cpuMaxCores(data)
		if parseErr != nil {
			return 0, 0, "", parseErr
		}
		effective = math.Min(effective, limit)
		if current != group {
			set, setErr := readRootFile(root, filepath.Join(current, "cpuset.cpus.effective"))
			if setErr != nil {
				return 0, 0, "", setErr
			}
			count, countErr := cpuSetCount(strings.TrimSpace(string(set)))
			if countErr != nil {
				return 0, 0, "", countErr
			}
			revision.Write(set)
			parentBudget := math.Min(limit, float64(count))
			if current == "." {
				parentBudget--
			} // The host control-core reserve applies here too.
			if totalAllocated > parentBudget {
				return 0, 0, "", errors.New("aggregate HALO allocation exceeds an ancestor CPU budget")
			}
		}
		if current == "." {
			break
		}
	}
	if math.IsInf(effective, 0) {
		return 0, 0, "", errors.New("CPU allocation is unbounded")
	}
	if data, readErr := readRootFile(root, filepath.Join(group, "cpuset.cpus.effective")); readErr == nil {
		count, countErr := cpuSetCount(strings.TrimSpace(string(data)))
		if countErr != nil {
			return 0, 0, "", countErr
		}
		effective = math.Min(effective, float64(count))
		revision.Write(data)
	} else {
		return 0, 0, "", readErr
	}
	return float64(usage) / 1e6, effective, revision.String(), nil
}

// haloHostBudget checks the root cpuset/quota as well as the advertised CPU count.
// A quota is a verified upper budget, not a promise about hypervisor scheduling.
func haloHostBudget() (float64, error) {
	root, err := os.OpenRoot("/sys/fs/cgroup")
	if err != nil {
		return 0, err
	}
	defer root.Close()
	set, err := readRootFile(root, "cpuset.cpus.effective")
	if err != nil {
		return 0, err
	}
	count, err := cpuSetCount(strings.TrimSpace(string(set)))
	if err != nil {
		return 0, err
	}
	limit := math.Min(float64(count), float64(model.GetNodeInfo().CpuCores))
	data, err := readRootFile(root, "cpu.max")
	if err == nil {
		quota, parseErr := cpuMaxCores(data)
		if parseErr != nil {
			return 0, parseErr
		}
		limit = math.Min(limit, quota)
	} else if !os.IsNotExist(err) {
		return 0, err
	}
	return math.Max(0, limit-1), nil
}

// cpuMaxCores reads cgroup-v2 quota/period; "max" means no quota at this level.
func cpuMaxCores(data []byte) (float64, error) {
	parts := strings.Fields(string(data))
	if len(parts) != 2 {
		return 0, errors.New("invalid cpu.max")
	}
	period, err := strconv.ParseFloat(parts[1], 64)
	if err != nil || period <= 0 || math.IsNaN(period) || math.IsInf(period, 0) {
		return 0, errors.New("invalid CPU period")
	}
	if parts[0] == "max" {
		return math.Inf(1), nil
	}
	quota, err := strconv.ParseFloat(parts[0], 64)
	if err != nil || quota <= 0 || math.IsNaN(quota) || math.IsInf(quota, 0) {
		return 0, errors.New("invalid CPU quota")
	}
	return quota / period, nil
}

// readRootFile bounds small cgroup metadata reads within an already opened root.
func readRootFile(root *os.Root, name string) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 65536))
}

// cpuSetCount expands Linux CPU ranges, counting a repeated CPU only once.
func cpuSetCount(value string) (int, error) {
	seen := make(map[int]bool)
	for _, part := range strings.Split(value, ",") {
		bounds := strings.Split(part, "-")
		if len(bounds) > 2 {
			return 0, errors.New("invalid effective CPU set")
		}
		first, err := strconv.Atoi(bounds[0])
		if err != nil || first < 0 {
			return 0, errors.New("invalid effective CPU set")
		}
		last := first
		if len(bounds) == 2 {
			last, err = strconv.Atoi(bounds[1])
		}
		if err != nil || last < first || last-first > 65536 {
			return 0, errors.New("invalid effective CPU range")
		}
		for cpu := first; cpu <= last; cpu++ {
			seen[cpu] = true
		}
	}
	if len(seen) == 0 {
		return 0, errors.New("empty effective CPU set")
	}
	return len(seen), nil
}
