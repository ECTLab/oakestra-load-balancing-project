# Installed Core HALO measurement contract

This document maps only files in this project. Routing is implemented in the
[companion network guide](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/skeleton-implementation-low-level.md).
Read [algorithm.md](algorithm.md) for units/accounting and the
[high-level guide](skeleton-implementation-high-level.md) for execution order.

## Local source map

| File | Change and purpose |
|---|---|
| [model/HALOTelemetry.go](../go_node_engine/model/HALOTelemetry.go) | Optional `HALOResourceReader`, cumulative provider/resource structs and window DTOs; general Service/Resources structs are unchanged. |
| [jobs/HALOTelemetryCollector.go](../go_node_engine/jobs/HALOTelemetryCollector.go) | `Run`, `Collect`, `HALOWindowDelta`, source/path differencing, lifecycle and bounded publication. |
| [mqtt/HALOTelemetry.go](../go_node_engine/mqtt/HALOTelemetry.go) | `ReportHALOTelemetry` through the existing connected client/topic, bounded delivery wait. |
| [mqtt/MqttClient.go](../go_node_engine/mqtt/MqttClient.go) | Synchronize access to the shared client and guard an absent client. |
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
handle for the container and `/run/halo` subtree, limits the payload to 1 MiB,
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

An outcome has `instance_ip`, optional `namespace_ip`, `succeeded`, `failed`.
The namespace disambiguates replicas sharing a physical worker address. Missing
required numeric fields or null values are invalid; they are not treated as
zero. Queue fields must be a consistent optional pair. Count/timestamp/finite
checks also run when forming the window.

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

`HALOWindowDelta` requires the same allocation/provider epoch and increasing
capture time. It differences CPU and cumulative request counters once. It
rejects decreases, nonfinite durations, an impossible open-attempt balance,
duplicate source/outcome identities and inconsistent complete path coverage.
An incomplete path breakdown does not erase whole-source completed counts.
With supported attribution, a later interval with no new unattributed outcome
can become complete again.

Every telemetry message has exactly these top-level fields:

```text
schema=1, kind="telemetry", epoch, sequence, start, end, instances, sources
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
broker configuration. The network publisher uses the same topic with
`kind="paths"`. No new listener or port is required. Publication checks client
connectivity and waits at most two seconds for delivery. Receipt does not mean
the cluster has completed a new solve.

## Collector lifecycle and extension points

`HALOTelemetryCollector.Run(ctx,publish)` owns its timer, defaults to five seconds,
rejects duplicate starts and recovers reader/publisher panics. `Collect(now)`
maintains one baseline per compatible runtime record. One asynchronous publisher
may be active; slow delivery does not create unlimited goroutines. Cancellation
stops the loop. Existing two-second monitoring remains separate.

To support another runtime, implement optional `model.HALOResourceReader` on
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

Academic sources: [system-model.tex](latex-reference/system-model.tex)
`eq:source-demand`, `eq:failure-observation`;
[method-cluster.tex](latex-reference/method-cluster.tex)
`eq:container-utilization`, `eq:processed-throughput`, `eq:cpu-linear-capacity`,
`eq:all-source-observation`, `eq:queue-measurement`. The network solve is linked,
not duplicated as a Core placement algorithm.
