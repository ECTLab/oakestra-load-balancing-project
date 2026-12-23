# Measurement semantics required by HALO

This document defines only Core's responsibility. The
[network algorithm](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/load-balancing-docs/algorithm.md)
defines routing and contains the full local/root equations. The exact local
implementation and JSON fields are in the [low-level guide](skeleton-implementation-low-level.md).

## One consistent observation window

NodeEngine reads cumulative counters twice for the same container allocation
and application epoch. With capture times t0 and t1, Delta=t1-t0. The default
collector period is five seconds; the actual measured duration is transmitted.
The first snapshot establishes a baseline and is not a window of zero requests.
Changing the container, allocation, provider epoch or required counters starts
a new baseline. A reset/mixed window is omitted and logged.

| Quantity | Where it is measured | Meaning |
|---|---|---|
| Allocated g | OCI quota plus cgroup/ancestor checks | Verified positive container CPU cores, not the sender's CPU |
| CPU T | Container cgroup v2 `cpu.stat` | Whole-container usage delta, converted from microseconds to core-seconds |
| Processed N | Destination application | Processing completions, including executed failures; pre-execution rejection is excluded |
| Arrivals A | Destination application | All actual arrivals at this instance, from local and foreign sources |
| Queue cohort | Destination application | Number of service starts and their total actual enqueue-to-start wait |
| Source demand | Calling application/gateway | Attempts started for a target service, not packets, bytes or selected flows |
| Terminal outcomes | Calling application/gateway | Successes and failures/timeouts completed in the interval |
| Open attempts | Calling application/gateway | Outstanding attempts at each boundary |
| Attempt duration | Calling application/gateway | Sum of monotonic start-to-terminal durations for completed attempts |
| Destination outcomes | Calling application/gateway | Terminal outcomes attributable to an actual destination identity |

A retry is a new attempt. An arrival at the destination is not added again as
source demand. A source without a target-service container can still originate
requests. Processing totals already include all senders; do not add sender
reports to them. A call to a different microservice belongs to that service.

## Capacity inputs

The cluster network manager computes:

```text
mean_used_cores = T / Delta
utilization = T / (g * Delta)
throughput = N / Delta
mu = N * g / T = throughput / utilization
usable = (1 - safety_margin) * mu
```

Core sends g, T, N and Delta rather than estimating mu itself. T must belong to
the complete container, not an HTTP handler or one child process. Valid CPU
usage cannot significantly exceed g*Delta. N and T must be positive for a new
capacity estimate. A measured idle window is different from an absent provider;
the network class may retain a compatible prior estimate only for a fresh idle
observation with unchanged allocation. It does not assign a cold instance a
made-up capacity.

CPU-based extrapolation assumes a stable request mix and CPU-related work.
Admission reserves a control core and prevents configured aggregate CPU
allocations from exceeding verified budgets. This still does not guarantee
wall-clock supply or the maximum throughput of an I/O-bound service.

## Attempt accounting and failures

For each source/target-service window:

```text
open_end = open_start + attempts_started - succeeded - failed
demand = attempts_started / Delta
mean_completed_duration = duration_seconds / (succeeded + failed)  # if nonzero
```

Duration is measured at the caller and includes network, remote wait and remote
processing. The remote API need not return its own processing time. Source
attempt counts and completed outcomes may differ because requests cross window
boundaries. Unknown attribution must still close the whole-source attempt.

When destination attribution is complete, the network class can compute a path
failure ratio `failed / (succeeded + failed)`. `unattributed_completed` allows a
supported provider to identify windows with unknown outcomes and recover coverage
on a later clean window. It does not turn an unknown failure into a known
destination failure. When replicas share a host address, their namespace
addresses distinguish their outcomes. Missing path data is not a measured zero
failure ratio.

## Optional queue measurement

`service_starts` and `queue_wait_seconds` are an optional pair. The second is
cumulative actual enqueue-to-service-start wait over that same start cohort.
Their window deltas yield an average only when the start count is positive.
Do not use current queue length as a duration, or subtract ping from a complete
request duration and call it queue time. The cluster's M/M/1 correction is an
approximation; Core supplies measured data and does not solve that model.

## Freshness and missing data

The provider atomically replaces a bounded JSON file, changes its epoch on reset,
and updates `observed_at` even while idle. The reader requires a fresh snapshot
and explicit required counters; absent/null is not zero. Unready, missing,
invalid, resetting or unsupported measurements are excluded/logged. Other valid
containers on the same worker can continue reporting.

The same Core `HaloTelemetry` class also measures independent host pings.
The default ping interval is 30 seconds, separate from the five-second report
interval. The report carries the mean of successful ICMP samples with its
measurement timestamp and expiry; ping is never inferred from application
response duration. NetManager emits no separate ping report.

## Academic mapping

| Core subject | Bundled source and exact labels |
|---|---|
| Attempt demand and path outcomes | [chapter3-1-system-model.tex](latex-reference/chapters/chapter3-1-system-model.tex): `eq:source-demand`, `eq:failure-observation` |
| Utilization, throughput, linear capacity | [chapter3-2-cluster-manager.tex](latex-reference/chapters/chapter3-2-cluster-manager.tex): `eq:container-utilization`, `eq:processed-throughput`, `eq:cpu-linear-capacity` |
| All-sender counts | [chapter3-2-cluster-manager.tex](latex-reference/chapters/chapter3-2-cluster-manager.tex): `eq:all-source-observation` |
| Queue cohort and correction | [chapter3-2-cluster-manager.tex](latex-reference/chapters/chapter3-2-cluster-manager.tex): `eq:queue-measurement`, `eq:queue-residual` |

Provider files, CPU admission checks, epochs and transport leases are engineering
contracts. They do not add a new mathematical optimization to Core.
