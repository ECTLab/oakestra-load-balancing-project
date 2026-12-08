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

func haloObservationPath(environment []string) string {
	for _, entry := range environment {
		if value, ok := strings.CutPrefix(entry, "HALO_OBSERVATIONS_PATH="); ok {
			return value
		}
	}
	return ""
}

func (r *ContainerRuntime) reserveHALO(service model.Service) error {
	if haloObservationPath(service.Env) == "" {
		return nil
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
	budget := float64(model.GetNodeInfo().CpuCores) - 1
	if budget <= 0 || used+float64(service.Vcpus) > budget {
		return fmt.Errorf("HALO CPU admission: %.2f cores used, %d requested, %.2f allocatable", used, service.Vcpus, budget)
	}
	haloAdmission.cores[key] = service.Vcpus
	return nil
}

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

func specQuota(spec *specs.Spec) (float64, error) {
	if spec.Linux == nil || spec.Linux.Resources == nil || spec.Linux.Resources.CPU == nil {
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
func (r *ContainerRuntime) ReadHALOSnapshot() ([]model.HALOResourceSnapshot, error) {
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
	allocationOK := budgetErr == nil && used <= float64(model.GetNodeInfo().CpuCores)-1
	result := make([]model.HALOResourceSnapshot, 0)
	for _, container := range containers {
		snapshot, enabled, readErr := readHALOContainer(ctx, container, admitted, allocationOK)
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

func readHALOContainer(ctx context.Context, container ctd.Container, admitted map[string]int,
	allocationOK bool) (model.HALOResourceSnapshot, bool, error) {
	var result model.HALOResourceSnapshot
	spec, err := container.Spec(ctx)
	if err != nil {
		return result, false, err
	}
	if spec.Process == nil {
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
	cpu, effective, revision, err := readHALOCgroup(int(task.Pid()))
	if err != nil {
		return result, true, err
	}
	provider, err := readHALOProvider(int(task.Pid()), providerPath)
	if err != nil {
		return result, true, err
	}
	allocationID := sha256.Sum256([]byte(container.ID() + "/" + info.CreatedAt.String() + "/" + revision))
	result = model.HALOResourceSnapshot{Service: taskid.ExtractServiceName(key), Instance: taskid.ExtractInstanceNumber(key),
		Revision: hex.EncodeToString(allocationID[:]) + "/" + provider.Epoch, CPUSeconds: cpu,
		AllocatedCores: effective, AllocationValid: allocationOK && admitted[key] > 0 &&
			math.Abs(cores-effective) < 1e-6 && math.Abs(float64(admitted[key])-effective) < 1e-6,
		CapturedAt: time.Now(), Provider: provider}
	return result, true, nil
}

// readHALOProvider uses a rooted filesystem handle; an app-controlled symlink
// cannot escape the container root. Atomic rename is the provider's write rule.
func readHALOProvider(pid int, filename string) (model.HALOProviderSnapshot, error) {
	var result model.HALOProviderSnapshot
	if !strings.HasPrefix(filename, "/run/halo/") || filepath.Clean(filename) != filename {
		return result, errors.New("provider must be a clean path under /run/halo/")
	}
	root, err := os.OpenRoot(fmt.Sprintf("/proc/%d/root", pid))
	if err != nil {
		return result, err
	}
	defer root.Close()
	file, err := root.Open(strings.TrimPrefix(filename, "/"))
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

func decodeHALOProvider(payload []byte, now float64) (model.HALOProviderSnapshot, error) {
	var result model.HALOProviderSnapshot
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
	return result, nil
}

func requireHALOFields(object map[string]json.RawMessage, names ...string) error {
	for _, name := range names {
		value, exists := object[name]
		if !exists || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return fmt.Errorf("provider is missing explicit %s", name)
		}
	}
	return nil
}

func readHALOCgroup(pid int) (float64, float64, string, error) {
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
			break
		} // The cgroup root has no CPU quota file.
		if readErr != nil {
			return 0, 0, "", readErr
		}
		parts := strings.Fields(string(data))
		if len(parts) != 2 {
			return 0, 0, "", errors.New("invalid cpu.max")
		}
		revision.WriteString(current + "=" + strings.TrimSpace(string(data)) + ";")
		if parts[0] != "max" {
			quota, qerr := strconv.ParseFloat(parts[0], 64)
			period, perr := strconv.ParseFloat(parts[1], 64)
			if qerr != nil || perr != nil || quota <= 0 || period <= 0 {
				return 0, 0, "", errors.New("invalid CPU quota")
			}
			effective = math.Min(effective, quota/period)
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

func readRootFile(root *os.Root, name string) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	return io.ReadAll(io.LimitReader(file, 65536))
}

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
