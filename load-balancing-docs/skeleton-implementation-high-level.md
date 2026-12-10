# Core HALO startup and measurement path

Only NodeEngine and its optional native-container reader change for HALO.
Root/cluster placement, scheduling policies, MongoDB models and legacy monitoring
keep their existing responsibilities. The
[network repository](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/skeleton-implementation-high-level.md)
owns all three routing classes.

```text
Existing service Env + Vcpus
  -> native containerd admission + CPU quota
  -> application cumulative file + container cgroup counters
  -> optional runtime HALOResourceReader
  -> NodeEngine balancing.HaloTelemetry (five-second counter windows)
cluster balancing/update -> same class (independent host-ping schedule/cache)
  -> one combined telemetry window
  -> existing worker MQTT client / balancing-report topic
  -> owning cluster network algorithm
```

## Deployment admission

Only a service with `HALO_OBSERVATIONS_PATH` opts in. The value must be a clean
path under `/run/halo/`, and `Vcpus` must be a positive integer. Before deployment,
the native container runtime reserves the request under its admission lock,
checks accepted/pending allocations and existing container quotas against the
host budget, and excludes one core for control work. It applies an OCI CPU CFS
quota. After a successful handoff, the container lifetime routine owns the
reservation. It releases it if creation fails or when the task exits. Existing
container quotas and pending reservations are counted once, without double counting.

Existing unbounded containers are not assigned invented quotas. They prevent a
verified new HALO admission, while their original non-HALO behavior is retained.
Sampling checks effective cpuset, quota and ancestor aggregate limits again;
an incompatible configuration invalidates the observation. No per-service
background-load model is introduced.

## Startup and independent cycles

The daemon assigns the initialized runtime reader to `balancing.Telemetry`
before MQTT can deliver target updates, then starts that same `HaloTelemetry`
object after normal MQTT/identity setup. Its default report period is five seconds. The original
two-second resource-monitoring loop is retained. The runtime dispatcher reads
only already initialized runtime instances that implement `HALOResourceReader`;
sampling does not initialize another runtime as a side effect.

The collector captures baselines, differences valid counters, checks source
accounting and emits one `kind=telemetry` message containing `instances`,
`sources` and `paths`. It allows one asynchronous publisher at a
time, with callback/reader panic recovery. MQTT delivery has a bounded wait and
requires a connected client. A slow publication does not spawn an unbounded
number of threads. Collection and network-layer computations are independent.

The same object's `ApplyTargets` receives the probe list from
`nodes/<worker>/net/balancing/update` through NodeEngine's existing MQTT client.
NetManager consumes the weight rows from that same message independently.
`HaloTelemetry` probes hosts every 30 seconds by default, or when new targets
arrive and have no current sample. At most eight hosts are probed concurrently,
with three one-second attempts each. Valid cached means are attached to every
five-second report, retaining their own timestamp and a lease of three ping
intervals. A target removed from the current list is also removed from the
cache. A failed ping is missing data, never a measured zero or an application
failure. NetManager has no telemetry loop or upward report publisher.

## Application instrumentation

The application or a real adapter writes cumulative request events atomically
inside its own container. Whole-container CPU is read externally from cgroup v2.
The source and destination roles are independent: a gateway may report attempts
to another service, while a destination reports its processing events. A service
can do both. A generic API response needs no processing-time header.

The provider must change epoch on reset and keep its timestamp fresh while idle.
The bounded rooted reader prevents a container-controlled path from escaping its
allowed provider directory. All required counters are explicit. The
[low-level contract](skeleton-implementation-low-level.md) defines every field,
including optional queue observations and incomplete path attribution.

## Invalid windows and restart

The first observation establishes a baseline. Configuration/epoch changes,
counter decreases, invalid CPU limits and inconsistent request accounting do not
become zero measurements. The collector logs and omits the affected window;
valid other containers continue. A later clean snapshot establishes/reuses a
baseline according to the counter rules. State is in memory and is rebuilt on
restart. The network layer must calibrate capacity from actual work again.
The original containerd startup/shutdown also cleans Oakestra containers; HALO
does not alter that behavior. For a NodeEngine debugging test, start the debugger
first and deploy the instrumented test instance afterwards.

For operational checks and actual breakpoints, use the single
[development manual](../debug-guide/README.md). The local field meanings are
also mapped to exact thesis labels in [algorithm.md](algorithm.md).
