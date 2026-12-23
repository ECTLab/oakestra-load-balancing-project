# Installed Core HALO measurement contract

This document maps only files in this project. Routing is implemented in the
[companion network guide](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/skeleton-implementation-low-level.md).
Read [algorithm.md](algorithm.md) for units/accounting and the
[high-level guide](skeleton-implementation-high-level.md) for execution order.

## Local source map

| File | Change and purpose |
|---|---|
| [balancing/types.go](../go_node_engine/balancing/types.go) | Optional `HALOResourceReader`, cumulative provider/resource structs and window DTOs; general Service/Resources structs are unchanged. |
| [balancing/halo_telemetry.go](../go_node_engine/balancing/halo_telemetry.go) | Single `HaloTelemetry` class: `Run`, `Collect`, `windowDelta`, `sourceDelta`, `ApplyTargets`, `probeTargets`, `pingHost`, `SendToCluster`; CPU/request/queue/ping state and lifecycle. |
| [mqtt/HALOTelemetry.go](../go_node_engine/mqtt/HALOTelemetry.go) | `ReportHALOTelemetry` through the existing connected client/topic, bounded delivery wait; receive probe targets and call `Telemetry.ApplyTargets`. |
| [mqtt/MqttClient.go](../go_node_engine/mqtt/MqttClient.go) | Synchronize access to the shared client, guard an absent client and subscribe to the existing balancing update topic; log subscription errors. |
| [virtualization/RuntimeDispatcher.go](../go_node_engine/virtualization/RuntimeDispatcher.go) | Register initialized runtimes, deduplicate aliases and expose optional HALO reading. No runtime is created just for a sample. |
| [containerd/HALOMetrics.go](../go_node_engine/virtualization/internal/containerd/HALOMetrics.go) | Opt-in validation/admission, whole-container CPU, ancestor budget checks and rooted atomic provider reader. |
| [containerd/ContainersManagement.go](../go_node_engine/virtualization/internal/containerd/ContainersManagement.go) | Minimal deployment hook: reserve/release and optional OCI CPU quota for opt-in services. |
| [daemon/nodeengined.go](../go_node_engine/internal/daemon/nodeengined.go) | Start the independent collector after existing MQTT/worker identity initialization. |

Dedicated HALO regressions were moved outside this code repository after verification; upstream tests remain. Root/cluster Core
Python services, scheduling classes, database schemas and legacy resource
messages are not extended for this routing method.

## Service opt-in and CPU rules

Use the existing service fields, not a new NodeEngine config schema:

```text
Vcpus: positive integer
Env includes: HALO_OBSERVATIONS_PATH=/run/halo/observations.json
```

The service descriptor/API may spell these fields using its existing JSON
names. The application must write that path; setting the variable does not
invent an instrumentation agent. The last environment occurrence wins. Paths
outside the clean `/run/halo/` subtree are rejected before deployment work.

`reserveHALO` protects concurrent pending reservations. `committedHALOCores`
counts actual bounded existing containers. `haloHostBudget` uses available CPU
and root cgroup limits, with one control core excluded. `WithCPUCFS` applies the
requested ceiling. `readHALOCgroup` verifies effective container/ancestor limits
and aggregate allocations. An unbounded legacy container, insufficient parent
budget or unsupported cgroup configuration prevents a verified measurement.
None of these checks guarantees hypervisor scheduling or exact throughput.

## Atomic cumulative provider file

The application writes a temporary file and renames it into place. It updates
`observed_at` regularly even with no traffic. The reader uses a rooted filesystem
handle for the container and a nested rooted `/run/halo` directory. Provider
file symlinks cannot leave that directory. The reader limits the payload to 1 MiB,
rejects unknown fields, and requires a snapshot no older than 250 ms at sampling.
Keep clocks synchronized. This is a local file, not a new HTTP endpoint/port.

| Provider field | Type and meaning |
|---|---|
| `schema` | Integer `1` |
| `epoch` | Nonempty bounded string changed whenever cumulative counters reset |
| `observed_at` | Unix seconds for this atomic snapshot |
| `ready` | Explicit boolean application readiness |
| `processed` | Cumulative processing completions, including executed failures |
| `arrivals` | Cumulative destination arrivals from every sender |
| `service_starts` | Optional cumulative start count; present with `queue_wait_seconds` |
| `queue_wait_seconds` | Optional nonnegative cumulative wait for that start cohort |
| `sources` | Explicit array of source/target-service cumulative records, possibly empty |

Each source record contains:

| Field | Meaning |
|---|---|
| `service`, `service_ip`, `source_ip` | Target-service ID, its semantic address, and caller namespace address |
| `attempts_started` | Cumulative starts; retries are separate attempts |
| `succeeded`, `failed` | Whole-source cumulative terminal outcomes |
| `open` | Current outstanding attempts |
| `duration_seconds` | Cumulative completed attempt duration measured monotonically |
| `path_coverage_complete` | Legacy explicit coverage statement |
| `path_outcomes_supported` | Optional capability for recoverable per-window attribution |
| `unattributed_completed` | Cumulative terminal outcomes lacking destination identity; required when `path_outcomes_supported=true` |
| `outcomes` | Explicit array of cumulative per-destination terminal outcomes |

An outcome has `instance_ip` and/or `namespace_ip`, `succeeded`, `failed`.
Supply the namespace when replicas share a physical host address. The cluster
uses the namespace first when attributing failures. Queue fields must be a
consistent optional pair. Each outcome must supply both `succeeded` and
`failed`. The reader rejects omitted or null required counts. Window
construction also validates counts, timestamps and finite values.

The [archived real HTTP test application](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/842768b7df7fec1dabec0b9014578a439baf16a0/debug-guide/examples/halo-service.go)
is available from the companion project history; retrieve it outside the checkout. It emits events from actual HTTP work;
its counters are not production fallback data. Other applications need an
equivalent real provider before opting in.

## Runtime cumulative snapshot

`ReadHALOSnapshot` returns `HALOResourceSnapshot` records with `Service`,
`Instance`, `Revision`, `CPUSeconds`, `AllocatedCores`, `AllocationValid`,
`CapturedAt`, `Provider`. Revision covers container/configuration identity.
`CPUSeconds` comes from whole-container `usage_usec / 1e6`, independent of an
application's own CPU estimate. Only compatible consecutive revisions can be
differenced.

## Window construction and MQTT payload

`HaloTelemetry.windowDelta` requires the same allocation/provider epoch and increasing
capture time. It differences CPU and cumulative request counters once. It
rejects decreases, nonfinite durations, an impossible open-attempt balance,
duplicate source/outcome identities and inconsistent complete path coverage.
An incomplete path breakdown does not erase whole-source completed counts.
With supported attribution, a later interval with no new unattributed outcome
can become complete again.

Every telemetry message has exactly these top-level fields:

```text
schema=1, kind="telemetry", epoch, sequence, start, end, instances, sources, paths
```

`instances` contains destination-window records:

```text
service, instance_number, allocation_id, allocated_cores, allocation_valid,
cpu_seconds, processed, arrivals, ready, window_seconds,
service_starts, queue_wait_seconds
```

The last two fields are nullable when queue measurement is unavailable; all
other counts describe this window, not lifetime totals. Each destination's
window can have its own measured duration.

`sources` contains source-window records:

```text
service, service_ip, source_ip, attempts_started, succeeded, failed,
open_start, open_end, duration_seconds, window_seconds,
path_coverage_complete, outcomes
```

Window `outcomes` has `instance_ip`, optional `namespace_ip`, `succeeded`, `failed`.
`path_outcomes_supported` and `unattributed_completed` are provider-side
accounting inputs; they are not added to this outgoing window schema.

`ReportHALOTelemetry` JSON-encodes the window on the existing
`nodes/<node-id>/net/balancing/report` topic, through the existing client and
broker configuration. Only NodeEngine publishes this combined report; NetManager sends no `kind="paths"`
stream. No listener, port or MQTT topic is added by this move. Publication checks client
connectivity and waits at most two seconds for delivery. Receipt does not mean
the cluster has completed a new solve.

### Ping records and target updates

`paths` contains `host_ip`, `rtt_seconds`, `samples`, `measured_at`, `valid_until`.
The RTT is the mean of successful ICMP probes in seconds; no success omits the
new sample. Cached samples have a lease of three configured ping intervals.
`Collect` excludes expired or later-than-window-end samples. CPU/request windows
retain their actual per-instance durations; a cached ping is not a five-second delta.

`ProbeUpdate` reads `schema`, `epoch`, `sequence`, `generated_at`, `valid_until`,
and `probes=[{host_ip}]` from the same complete worker update that NetManager
receives. NodeEngine reads the probe fields from HALO updates. An L3 update
leaves the current targets intact.
`ApplyTargets` validates versions and unicast addresses, then replaces the
target set. A membership change wakes the telemetry loop and discards cached
samples for removed hosts. Renewal of an active, unchanged set follows the
normal ping schedule. An expired target update cannot start a new batch. A
measurement that finishes after its host was removed cannot restore that host
to the cache. One probe batch and one sender can run at a time.

The package contains one telemetry class and its data types. The containerd
reader stays in the runtime package because it needs native task/cgroup access;
it supplies cumulative snapshots and does not schedule or publish reports.
The MQTT file is a transport adapter, not another telemetry class.

## Collector lifecycle and extension points

`HaloTelemetry.Run(ctx,publish)` owns both schedules: `Interval` defaults to five
seconds and `PingInterval` to thirty seconds. It rejects duplicate starts and
recovers reader/publisher panics. `Collect(now)`
maintains one baseline per compatible runtime record. One asynchronous publisher
may be active; slow delivery does not create unlimited goroutines. Cancellation
stops the loop. Existing two-second monitoring remains separate.

Set `Interval` and `PingInterval` on `balancing.Telemetry` before `Run` starts,
for example in its initializer in `balancing/halo_telemetry.go`. These values are
read at startup; apply source changes through the normal NodeEngine rebuild.

To support another runtime, implement optional `balancing.HALOResourceReader` on
that initialized runtime with equivalent actual counters and allocation checks.
Do not substitute host CPU percentages, packet counts or artificial defaults.
A different routing policy with these same measurements requires no further
Core change; implement its worker/cluster/root classes in the Net project.

## Verification and academic references

From `go_node_engine`, build with `go build ./...` and run the existing upstream
tests where applicable. Dedicated jobs/provider regressions and helper tests
were replayed from their separate private directory before being removed from
the current code tree. The debug helpers
build before replacing the running worker. See the
[development manual](../debug-guide/README.md) for exact live breakpoints and
the dated test scope.

Academic sources: [chapter3-1-system-model.tex](latex-reference/chapters/chapter3-1-system-model.tex)
`eq:source-demand`, `eq:failure-observation`;
[chapter3-2-cluster-manager.tex](latex-reference/chapters/chapter3-2-cluster-manager.tex)
`eq:container-utilization`, `eq:processed-throughput`, `eq:cpu-linear-capacity`,
`eq:all-source-observation`, `eq:queue-measurement`. The network solve is linked,
not duplicated as a Core placement algorithm.

## Changes compared with the original project

Comparison baseline: upstream `develop` commit `eb8a57beb53340f7c9e151d58e9d113ac7edb0ab`.
The table lists modified **pre-existing production files**, separately from
new production files; debug tooling and documentation are not source hooks.

| Pre-existing file | Reason |
|---|---|
| [go_node_engine/go.mod](../go_node_engine/go.mod) | Use the already pinned x/net module directly for ICMP; no version change. |
| [go_node_engine/internal/daemon/nodeengined.go](../go_node_engine/internal/daemon/nodeengined.go) | Assign the optional runtime reader and start the sole telemetry object. |
| [go_node_engine/mqtt/MqttClient.go](../go_node_engine/mqtt/MqttClient.go) | Reuse/protect the MQTT client and dispatch probe-target updates. |
| [go_node_engine/virtualization/RuntimeDispatcher.go](../go_node_engine/virtualization/RuntimeDispatcher.go) | Expose snapshots from already initialized optional runtime readers. |
| [go_node_engine/virtualization/internal/containerd/ContainersManagement.go](../go_node_engine/virtualization/internal/containerd/ContainersManagement.go) | Optional CPU admission/reservation and quota hook for opt-in containers. |

New production files at this baseline:

- [go_node_engine/balancing/halo_telemetry.go](../go_node_engine/balancing/halo_telemetry.go)
- [go_node_engine/balancing/types.go](../go_node_engine/balancing/types.go)
- [go_node_engine/mqtt/HALOTelemetry.go](../go_node_engine/mqtt/HALOTelemetry.go)
- [go_node_engine/virtualization/internal/containerd/HALOMetrics.go](../go_node_engine/virtualization/internal/containerd/HALOMetrics.go)

The separate original-file documentation change is
[`SKILLS/troubleshoot-oakestra.md`](../SKILLS/troubleshoot-oakestra.md).
The former HALO files under `jobs` and `model` were themselves additions to the
baseline; their current replacements are under `balancing`, not extra copies.
General service/database structs and placement algorithms remain unchanged.

## Existing worker identity and component role

This telemetry object runs in the NodeEngine worker process. Its identity and
cluster membership come from Oakestra's normal startup:

| Existing source | Information already available |
|---|---|
| [model/Node.go](../go_node_engine/model/Node.go), `GetNodeInfo()` | Assigned `Id` and `ClusterAddress` |
| [config/config.go](../go_node_engine/config/config.go), `ConfFile` | Configured `ClusterAddress` and `ClusterPort` |
| [requests/ClusterManagerRequests.go](../go_node_engine/requests/ClusterManagerRequests.go), `HandshakeAnswer` | Assigned `NodeId` and cluster `MqttPort` |
| [daemon/nodeengined.go](../go_node_engine/internal/daemon/nodeengined.go) | Writes the returned worker ID into the existing model and initializes MQTT using the handshake/configuration |
| [requests/NetManagerRequests.go](../go_node_engine/requests/NetManagerRequests.go), `RegisterSelfToNetworkComponent` | Gives the same assigned worker ID and cluster address to NetManager |
| [mqtt/MqttClient.go](../go_node_engine/mqtt/MqttClient.go) | Uses that worker ID and cluster broker for delivery |

`HaloTelemetry.Run` receives a publication callback bound to that existing
connection. The callback places the assigned worker ID in the MQTT topic.
The report therefore needs no duplicate role, worker ID or parent-address fields.

A controller and worker may share a physical host. The NodeEngine process
continues using its own registered worker membership, while the controller runs
its own policy object. Runtime roles come from their component entry points.

A new routing policy consuming the same measurements reuses this telemetry
unchanged. New routing classes and their selection points belong to the
[Net guide](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/skeleton-implementation-low-level.md).
