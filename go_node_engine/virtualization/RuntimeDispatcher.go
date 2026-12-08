package virtualization

import (
	"sync"

	"go_node_engine/balancing"
	"go_node_engine/model"
	"go_node_engine/util/iotools"

	// make sure all runtimes are initialized
	_ "go_node_engine/virtualization/internal/containerd"
	_ "go_node_engine/virtualization/internal/crosvm"
	_ "go_node_engine/virtualization/internal/unikernel"

	virtrt "go_node_engine/virtualization/internal/runtime"
)

type RuntimeManager struct {
	info         virtrt.RuntimeInfo
	initializers map[string]func() virtrt.Runtime
	active       sync.Map // Already initialized runtimes; telemetry must not start a new runtime.
}

func NewRuntimeManager() (*RuntimeManager, error) {
	runtimeDirPath, err := iotools.CreateOakestraRuntimeDir()
	if err != nil {
		return nil, err
	}

	stateDirPath, err := iotools.CreateOakestraStateDir()
	if err != nil {
		return nil, err
	}

	cacheDirPath, err := iotools.CreateOakestraCacheDir()
	if err != nil {
		return nil, err
	}

	info := virtrt.RuntimeInfo{
		RuntimeDirPath: runtimeDirPath,
		StateDirPath:   stateDirPath,
		CacheDirPath:   cacheDirPath,
	}

	onceInitializers := make(map[string]func() virtrt.Runtime)
	for name, initializer := range virtrt.GetInitializers() {
		onceInitializers[name] = sync.OnceValue(func() virtrt.Runtime {
			return initializer(info)
		})
	}

	return &RuntimeManager{
		info:         info,
		initializers: onceInitializers,
	}, nil
}

func (m *RuntimeManager) GetRuntime(runtime model.RuntimeType) virtrt.RuntimeInterface {
	instance := m.initializers[string(runtime)]()
	m.active.Store(runtime, instance)
	return instance
}

func (m *RuntimeManager) GetRuntimeMonitoring(runtime model.RuntimeType) virtrt.RuntimeMonitoring {
	instance := m.initializers[string(runtime)]()
	m.active.Store(runtime, instance)
	return instance
}

// ReadHALOSnapshot consults optional capabilities of initialized runtimes only.
// A containerd alias may expose the same task, so return each identity once.
func (m *RuntimeManager) ReadHALOSnapshot() ([]balancing.HALOResourceSnapshot, error) {
	var result []balancing.HALOResourceSnapshot
	var firstError error
	seen := make(map[string]bool)
	m.active.Range(func(_, value any) bool {
		reader, ok := value.(balancing.HALOResourceReader)
		if !ok {
			return true
		}
		snapshots, err := reader.ReadHALOSnapshot()
		if err != nil && firstError == nil {
			firstError = err
		}
		for _, snapshot := range snapshots {
			key := snapshot.Service + "/" + snapshot.Revision
			if !seen[key] {
				result = append(result, snapshot)
				seen[key] = true
			}
		}
		return true
	})
	return result, firstError
}
