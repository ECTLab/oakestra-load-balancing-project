# HALO measurement support in the Core project

This repository owns all HALO worker telemetry: real request/queue observations,
whole-container CPU and independent destination-host pings. It sends one report to
the existing cluster network manager. The routing classes, base-cost solve,
root spare-capacity split and WRR belong to the
[network project](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/readme.md).
Core placement schedulers and their selection classes are unchanged.

Adding a routing method belongs to Net's
[class-extension guide](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/reference-algorithms.md#add-another-method-with-the-existing-contracts),
which maps each class, calculation, reference and breakpoint. Do not add an
unused routing class to Core merely to mirror Net's directory. If a method
requires an additional real observation, use this project's existing runtime
provider, `HaloTelemetry` and MQTT boundary described below; update the matching
receiver contract deliberately. Existing CPU/ping totals cannot supply L3 P99
or C3 server processing/queue feedback.

The installed collector is optional per container. Native containerd services
opt in with `HALO_OBSERVATIONS_PATH=/run/halo/observations.json` in the existing
service `Env` and a positive integer `Vcpus`. The application writes actual
cumulative request counters there. NodeEngine verifies the CPU allocation,
differences observations into five-second windows, attaches fresh cached pings
and publishes through its
existing MQTT client. No database schema or general service struct is extended.

| Read next | Content |
|---|---|
| [Algorithm support](algorithm.md) | Observation meanings, CPU capacity inputs and accounting rules |
| [High-level implementation](skeleton-implementation-high-level.md) | Startup, runtime admission, collection, delivery and failures |
| [Low-level implementation](skeleton-implementation-low-level.md) | Every local file, provider/wire field, validation and extension point |
| [Remote development manual](../debug-guide/README.md) | Project-only setup, NodeEngine breakpoints, Debug/Release and tests |

The [bundled LaTeX](latex-reference/chapters/chapter3-method.tex) is the shared academic source;
the English guides state the Core contract without requiring it. Use only the
base cost variant. No histogram objective or background load between services
is collected or added.

## One telemetry class

[balancing/halo_telemetry.go](../go_node_engine/balancing/halo_telemetry.go)
contains `HaloTelemetry`: sampling, counter deltas, ping targets/cache, independent
ping scheduling and bounded upward sending. Its DTOs are in
[balancing/types.go](../go_node_engine/balancing/types.go). The old jobs collector
and model telemetry file were moved here; there is no duplicate collector.
The runtime driver reads container counters and the MQTT adapter carries messages;
neither owns a telemetry timer. NetManager only installs weights/selects destinations.

## Supported boundary

The initial implementation supports native containerd with cgroup v2, verified
CPU quotas and sufficient aggregate parent CPU budget. VMs, cgroup v1 and
uninstrumented applications are not assigned substitute measurements. Existing
non-opt-in containers retain their original deployment behavior, although an
unbounded container prevents a new HALO allocation from being verified safely.

An enforced CPU ceiling is not a guarantee of CPU supply or service throughput.
Cold instances need real calibration traffic before the network manager can
estimate capacity. Request/queue events come from the application or a real
instrumentation adapter, not from packet counts or fabricated response fields.
