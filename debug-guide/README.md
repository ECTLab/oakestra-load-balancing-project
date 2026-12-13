# Oakestra core: complete remote development manual

This is the single English manual for this project's development environment. Run every Windows command below from this repository's root. Application source stays on Linux; the laptop provides VS Code, a password store and the launcher. Debug, Release and Tsung run on the selected Linux hosts.

This repository owns orchestration, placement and NodeEngine. The networking algorithm, network service managers and worker NetManager belong to the separate network repository.

The companion Net repository owns the worker/cluster/root routing classes. Its [routing-class guide](https://github.com/ECTLab/oakestra-net-load-balancing-project/blob/lb_develop/debug-guide/README.md#10-three-layer-algorithms-timers-and-breakpoints) describes the installed HALO classes. Core placement retains its existing
execution path; an opt-in NodeEngine collector now supplies actual request/CPU
windows without replacing legacy resource monitoring.

## 1. Prepare the laptop and private inventory

Install Visual Studio Code and the Windows OpenSSH Client once. Git is needed for your normal source-control workflow. Use **Windows PowerShell 5.1 (`powershell.exe`)**, and open it in this checkout:

```powershell
Set-ExecutionPolicy -Scope Process Bypass
$dev = ".\debug-guide\Develop.ps1"
& $dev -Action Configure -Edit
```

This creates or opens the private inventory at `%LOCALAPPDATA%\Oakestra\Lab\inventory.json`. Fill the placeholders using your own deployment. The checked-in [example](config/inventory.example.json) contains no real server addresses or credentials. Each server entry has:

| Field | Meaning |
|---|---|
| `alias` | A unique short name used in commands and the server menu. |
| `ip` | The actual IP address or DNS name, entered only in the private inventory. |
| `hostname` | The exact output of `hostname` on that Linux server. |
| `role` | `root`, `cluster`, `worker` or `loadgen`. |
| `cluster` | Optional documentation of a worker's cluster; it does not reconfigure Oakestra. |

Keep one root and add as many clusters, workers and load generators as needed. The two `repositories` entries describe the core and network checkouts, including their HTTPS URL, branch and directory. `remoteRoot` is their common Linux parent directory.

Verified SSH public host keys belong in `known_hosts` beside the private inventory. For an added host, run:

```powershell
& $dev -Action TrustHost
```

Select that host, compare the displayed fingerprints with its console, and accept only the matching keys. Existing verified keys are retained. Then prepare the isolated laptop environment:

```powershell
& $dev -Action Prepare
```

Only missing project extensions are installed. VS Code settings, SSH configuration and extension files live under `%LOCALAPPDATA%\Oakestra\VSCode`; ordinary VS Code settings and unrelated projects are unaffected. Repeated launches use the cached setup. Matching Linux VS Code Server versions and extensions are reused; upgrading the laptop editor can require its matching remote server once.

## 2. Prepare Linux hosts once

For this existing lab the hosts are already prepared. Power on the configured root, cluster controllers and workers before a full F5 run; the load generator is needed only for traffic. The laptop must reach their SSH endpoints through the lab network or VPN. Do not reinstall Oakestra for daily coding. A new controller or worker must first have a normal, working Oakestra deployment for its role; the development helpers reuse those containers, service configurations and runtime images. All managed SSH sessions use `root` and password authentication.

For a new development host, add it to the private inventory and trust its key, then run:

```powershell
& $dev -Action Provision
```

Select the new host. Provision sends the private inventory and known keys outside Git, installs missing development tools, clones missing core/network checkouts, prepares source Release and the editor environments. Existing Git checkouts are never pulled, reset or replaced. It does not wipe applications or databases. Keep existing checkouts' guide files current before provisioning; automatic replacement of someone else's source is intentionally avoided.

A new load generator needs Linux with `apt-get`; Provision installs missing Tsung/tmux once. It uses system Python and does not need the backend Go toolchain. Network access is needed for missing packages or a first clone, not for ordinary cached launches.

## 3. Save and reuse each host's password

Open a workspace:

```powershell
& $dev
```

Choose a server. The first use asks for its password in PowerShell and saves it encrypted with Windows DPAPI for the current Windows user. Missing peer passwords are also collected in PowerShell once, because F5 prepares the other backend layers.

Later launches show:

```text
Use saved root password for <alias> [<address>]? [Y/n]:
```

Press **Enter** for Yes. Answer **N** to enter and replace that host's password. Passwords are separate for each address and never stored in a Markdown file, workspace, command-line argument or Linux configuration file. The local UI extension supplies them to the F5 deployment task in memory. No SSH login key is installed and the servers' authentication method is unchanged.

Remote SSH and F5 do not ask for the same saved passwords again. Workspace Trust or a newly changed SSH host key is a separate editor/host-verification decision. The launcher reuses the Oakestra window by default. Add `-NewWindow` to keep another host/component open in a separate Oakestra window. Authentication does not create extra windows, and unrelated VS Code windows are left open.

Running the launcher with no arguments starts a guided menu: **Action → Server → Component → Debug/Release**. Enter a listed number or name; press **Enter** to accept the displayed `[default]`. Invalid menu input is retried. The component list comes from this repository's manifests and is filtered by the selected host's role, so adding inventory hosts does not require editing the launcher. **Ctrl+C** cancels.

Concurrent launchers take turns updating the shared Oakestra editor profile
on the laptop. They can open independent remote workspaces after setup.
Regenerating a workspace leaves its previous complete file available until the
new file is ready. Unchanged workspace files are reused.

| Setting | Default and selection |
|---|---|
| Action | `Open`; the menu also offers checks, load operations, laptop setup, host provisioning, inventory editing and host-key review. |
| Server | First compatible entry in the private inventory; select its number or alias. |
| Component | The ordinary component for the role, marked `[default]`; all other components owned by this project and role are listed. |
| Mode | `Debug`; select `Release` for execution without breakpoints. A load-generator workspace is an editor/tmux workspace. |
| Load source | `NewGET`, or choose `ExistingXML` and a recent private file / enter its path. |
| Generated workload | `ArrivalRate=5`, `DurationSeconds=60`, `MaxUsers=1000`; omitted values are editable in the guided load flow. |
| Target URL | Required when generating a workload; no endpoint is guessed. |
| XML output / Run ID | Unique private XML path / unique run name; Enter keeps the generated value. Existing output files are protected; overwrite defaults to No. |
| `InventoryPath` | `%LOCALAPPDATA%\Oakestra\Lab\inventory.json`; use `Configure` to edit the private inventory, or supply a different private path. |
| `NoOpen` | Off; the guided Open flow asks whether to open VS Code, default Yes. `Check` never opens it. |
| `NewWindow` | Off; reuse the editor window. Add this switch for separate concurrent host/component windows. |
| `ForceSetup` | Off; the guided refresh question defaults to No and reuses the cached editor. |
| `Edit` | Off for an explicit Configure command; the guided Configure flow offers Notepad with default Yes. |
| Saved password / new host key | Reuse password: Yes. Trust a newly reviewed host key: No. |

Valid explicit arguments skip their selection questions. Use `-Interactive` to ask for other omitted settings, for example `& $dev -Action Check -Interactive`. For automation, `-NonInteractive` uses defaults and saved passwords without prompts; invalid input, a missing required URL/file or an unavailable saved password fails with a message. It never trusts a new SSH host key. Do not combine the two switches. PowerShell also checks the declared action/mode choices and numeric bounds before running the script.

Component/host typos, invalid numbers, URL errors and malformed/incompatible XML are handled before SSH. Missing configuration, file-access failures and connection errors produce a short message; add `-Verbose` for the script location. A failed remote command is not automatically retried: check its state before repeating a deployment or load run. `LoadNew` only creates a local private XML file and does not require a server connection.

## 4. Choose this project's component

| Host role | Components owned by this repository |
|---|---|
| Root | `system_manager`, `root_scheduler`, `jwt_generator`, `root_resource_abstractor`, `root_addons_manager`, `root_addons_monitor`, `marketplace_manager` |
| Cluster | `cluster_manager`, `cluster_scheduler`, `cluster_resource_abstractor`, `cluster_addons_manager`, `cluster_addons_monitor` |
| Worker | `nodeengined` |

Choose the component from the role-filtered menu; Enter selects the marked default. To select a component explicitly:

```powershell
$clusterAlias = Read-Host 'Cluster alias from the private inventory'
& $dev -HostAlias $clusterAlias -Component cluster_manager -Mode Debug
```

For an invalid component or host-role mismatch, the launcher offers the valid choices again; -NonInteractive fails with that list before SSH. The lower-left VS Code indicator must show the intended remote alias. Open files under the remote checkout, not a laptop `D:` path or the older installed source tree. The generated workspace is under `debug-guide/.runtime/workspaces` on that host.

## 5. Debug, deploy and inspect output

1. Edit the remote source and save it.
2. Select this component's **Debug** profile in Run and Debug.
3. Set a breakpoint on an executable statement and press **F5**.
4. Enter the saved-password reuse answer only in the laptop launcher; the deployment task receives its credentials automatically.

F5 prepares root, clusters and workers in dependency order, then deploys the selected target. Running peer releases with unchanged source are reused; changed/stopped releases are rebuilt or started from their own checkouts. Existing tracked peer debuggers are preserved, including a peer paused at a breakpoint; preparation skips its API health wait. Open separate windows with `-NewWindow` to debug different components together. Do not launch two sessions for the same component, or both worker daemons on one worker: worker preparation coordinates that pair. If an interrupted peer still has a debug ownership record, restore it using section 9. Source edits are not copied between servers; use Git when the same change must run elsewhere.

The selected component must pass its build/check before peer preparation begins. Each peer must also pass its build/check before replacement, in both Debug and Release. Go uses `go build` for the selected binary. Python sources (including shared library sources for packaged services) are compiled with the deployment image's interpreter. For a Python routing algorithm, a separate check imports the selected object and checks the existing `Algorithm` protocol: required methods must exist, accept the expected arguments, and have no duplicate definitions. This check starts no application listener or database initialization.

A failed build/check exits before the component is stopped, renamed or recreated. VS Code's project workspace sets `debug.onTaskErrors=abort`; compiler/check errors appear in the task terminal, and Debug-task errors are also linked in Problems. Fix the indicated source and run again. If you explicitly stopped a previous debugger to restart it, that stop has already restored its Release service. Runtime errors depending on actual requests are still inspected in the debugger after startup. Existing toolchains and cached images are reused.

When editing one algorithm method, replace that method's body and preserve the other methods in the class. For example, adding a second `on_cluster_report` in place of `send_to_cluster` removes the send method; the predeployment contract check rejects that class. Temporary test fields stay in your remote working copy unless you deliberately commit them.

| Key or view | Use |
|---|---|
| F9 | Add or remove a breakpoint on the selected executable line. |
| F10 | Step Over the current statement. |
| F11 | Step Into your function. |
| Shift+F11 | Step Out to its caller. |
| F5 while paused | Continue until the next breakpoint. |
| Ctrl+Shift+F5 | Save, stop, rebuild/redeploy and start the selected Debug or Release profile again. |
| Shift+F5 | Stop Debug and restore the saved service state. |
| Variables / Watch / Call Stack | Inspect values and callers while paused. |
| Debug Console | Python/Go stdout and stderr, including `print`. |
| Terminal | Build output and the selected component's service/file logs. |

The Terminal identifies the source of each followed record, such as a
container, journal, or regular log file. The Python manager writes its
records to stdout and its rotating file. The same record can appear under
both source labels. A slow Terminal has a limited display buffer. If it fills,
the viewer reports skipped chunks and Stop can still restore the service.
Read the original service log or its log file when you need the retained
records.

Python uses `justMyCode`; ordinary third-party library internals are skipped. Go Debug disables optimization/inlining. Worker management CLI profiles are separate from daemon debugging and do not restart daemons. Pausing a real distributed process can delay requests that need it.

NetManager belongs to the companion Net repository. For worker **NetManager** debugging, `waiting for NodeEngine registration` is expected during startup. The helper requests the NodeEngine start when the debug process has created its registration socket. The first report is sent after the registration HTTP response completes.

The worker helper covers both NetManager and NodeEngine if VS Code skips
`postDebugTask`. It starts restoring the saved services after three minutes
with no debug process, or about five seconds after a running debug process
exits. Service startup may take longer. A process paused at a breakpoint
continues to own its session. The helper logs progress to
`~/.cache/oakestra-debug/<repository>/worker-resume.log`.

For Python runtime errors, enable **Raised Exceptions** in the Breakpoints pane
when you need to stop before an exception handler catches the error; disable it
again when expected library exceptions are too noisy. For Go, ordinary `error`
returns are values: put the breakpoint in the relevant `if err != nil` branch.
For a recovered callback panic, break in its recovery/logging block. A handled
error can leave the process running normally; logs and watches show what was
rejected. Predeployment checks do not replace these runtime breakpoints.

**Run again:** select the desired Debug or Release profile, then press **Ctrl+Shift+F5** or use **OAK: Rebuild and Run Again** in the debug toolbar/Command Palette. It saves files, stops the old session, waits for its cleanup and starts the selected profile with its build/deployment task again. F5 in a paused session remains Continue. After updating the local control extension, reload the Oakestra window once. A breakpoint in a request handler needs an actual request through that handler; a startup breakpoint is reached when the service starts.

The rerun command confirms the session-end event and successful cleanup task.
It can proceed when both finish even if an adapter leaves its Stop API response
pending. A missing end event, failed cleanup or cleanup timeout still blocks a
new deployment and reports the error.

## 6. Run Release without breakpoints

Choose the component's **Release (no breakpoints)** profile and press F5. Or open with Release selected:

```powershell
& $dev -HostAlias $clusterAlias -Component cluster_manager -Mode Release
```

The selected source is rebuilt/deployed and the live log terminal remains available. Stopping the Release log viewer leaves the service running. Stop the current viewer/session before redeploying the same component. Cached toolchains are reused; changing dependency requirements can require a dependency rebuild.

## 7. Create, deploy and run Tsung from the laptop

The load-generator remote workspace offers Tsung status, attach and stop tasks; start runs from the laptop command below. Keep the debugger open and use a second PowerShell terminal in this repository. Set `$dev` as above and enter the actual application endpoint only at runtime:

```powershell
$url = Read-Host 'HTTP(S) endpoint to test'
& $dev -Action LoadRun -TargetUrl $url -ArrivalRate 5 -DurationSeconds 60 -MaxUsers 1000
```

This single command creates a private Tsung XML file on the laptop, uploads it to the chosen load generator and starts it inside the owned `oakestra-tsung` tmux session. With one configured load generator it is selected automatically; with several, use the menu or `-HostAlias`.

To create and edit a workload before running it:

```powershell
& $dev -Action LoadNew -TargetUrl $url -ArrivalRate 5 -DurationSeconds 60
# The command prints the private XML file path.
$xml = Read-Host 'Path of the XML file to edit/run'
notepad $xml
& $dev -Action LoadRun -WorkloadFile $xml
```

| Parameter | Meaning |
|---|---|
| `ArrivalRate` | New user sessions per second, not a guaranteed request rate. The generated session makes one GET. |
| `DurationSeconds` | Duration of the arrival phase; active sessions can finish afterward. |
| `MaxUsers` | Limit for the local Tsung VM. |
| `WorkloadFile` | An existing custom XML file instead of the generated GET workload. |
| `RunId` | Optional unique run name; finished results are not overwritten. |

The tmux command raises the workload's soft open-file limit to its existing hard
limit. This affects only that workload and its children. Set explicit
`idle_timeout` and `connect_timeout` values in custom XML when an overload test
must finish within a fixed time.
To bound the entire custom run, also set `duration` and `unit` on `<load>`;
the arrival phase alone does not impose that bound
([Tsung documentation](https://tsung.readthedocs.io/en/stable/conf-load.html)).
Record any sessions still active at that limit when interpreting results.

Custom XML must keep its Tsung clients local with `host="localhost" use_controller_vm="true"`. Tsung distributed Erlang/SSH client startup is outside this password-based launcher. Add a separate inventory load-generator entry to run from another machine. Use the same selected alias for status, stop and fetch:

```powershell
& $dev -Action LoadStatus
& $dev -Action LoadStop
& $dev -Action LoadFetch
```

LoadStatus reports the current run and recent output. LoadStop stops only this launcher's Tsung controller/tmux session and preserves files. LoadFetch downloads the finished run's compressed configuration, console output and native Tsung logs to `%LOCALAPPDATA%\Oakestra\Results`. A stopped run is marked interrupted rather than reported as a completed benchmark.

Generated workloads are under `%LOCALAPPDATA%\Oakestra\Workloads`; Linux results are under `/root/.cache/oakestra-debug/tsung`. These files can contain actual target addresses, so they stay outside Git. A generated file inside the checkout is allowed only under ignored `debug-guide/.runtime`. Debugger pauses and request timeouts affect load-test measurements; use Release for ordinary performance measurements.

## 8. Add a cluster or worker

1. Set up that server's ordinary Oakestra role and its correct cluster membership/networking.
2. Add a unique alias/address/hostname/role entry to the private inventory. No fixed server count exists in the launcher or peer runner.
3. Run `TrustHost`, then `Provision` for the new alias. Its password is captured in PowerShell.
4. Open the project normally. The private inventory is propagated to backend peers, and F5 includes the added role automatically.

Inventory changes describe the debug/deployment topology; they do not change NodeEngine's actual cluster association or create service instances. Each server keeps independent Git changes. The core and network helpers each own their own components.

## 9. Recover and understand the files

| What you see | What to do |
|---|---|
| Unknown component or host role | Select a choice offered by the launcher. An invalid explicit profile is rejected before the rerun command stops the current session. |
| Build or callback error | Open **Problems** or the failed task terminal. The preflight stops before deployment. Fix the reported file and run the selected profile again. |
| Hollow breakpoint or pending request | Check the Debug profile, host and saved source. Press F5 to continue a paused process. Trigger the handler again or use a startup breakpoint. |
| Another session already owns the component | Use that session's **Shift+F5** and wait for its recovery task. On one worker, choose either NodeEngine or NetManager at a time. |
| SSH password changed or VS Code Server download is pending | Reopen through the launcher. Answer **N** to replace a saved password, or open **Output → Remote - SSH** to see the server download. |
| The log viewer failed during cleanup | The restore command still attempts service recovery. Read its final status in the task terminal. |

Cancelling a Debug launch during preflight stops the selected build. If cancellation arrives during replacement, the launcher finishes that operation and restores the Release owned by that session. One Window sends the same cancellation when its SSH input closes.

After an interrupted debugger, end its adapter/process, then use the owning project's remote terminal:

```bash
python3 debug-guide/helpers/linux/console.py restore cluster_manager
```

On this project's worker, substitute `nodeengined`. Recovery checks the selected
component and whether its debug process is still alive. If another component
owns the worker session, open that component's workspace and stop it there.

For a compile-only check, run the command for your target from its remote
checkout while its Debug session is closed.

```bash
python3 debug-guide/helpers/linux/manager.py build cluster_manager
bash debug-guide/helpers/linux/build-worker.sh nodeengined debug
```

A successful build checks syntax and imports covered by preflight. Use a
test request to check runtime behavior before a measured Release run. A paused
live service can delay requests. A source-based manager uses files from its
checkout. If a broken edit affects startup, revert the edit before restoring
or redeploying the manager.

Backups and database resets use separate maintenance commands.

Each component has one log viewer at a time. The viewer closes each finished
reader before reconnecting after a service restart. When a peer debugger exits,
deployment preparation allows five seconds for its Release recovery before
reporting an interruption. If it reports an interruption, run the restore
command for that peer's component.

| Directory | Contents |
|---|---|
| `Develop.ps1` | The single Windows entry point for setup, editor, checks, provisioning and Tsung. |
| `helpers/windows` | Credential adapter source and its local UI extension. |
| `helpers/linux` | Source deployment, debugging, log viewing and load helpers. |
| `config` | Public component manifests and address-free inventory example. |
| `templates` | VS Code workspace templates without credentials/real lab addresses. |
| `images` | Cached development-image definitions. |
| `reports` | Structured verification records. |
| `.runtime` | Ignored generated/build/test files. |

The private inventory, SSH keys, passwords and live workload files must never be staged. Existing published Git history is not rewritten by this guide. General documentation: [Remote SSH](https://code.visualstudio.com/docs/remote/ssh), [debugging](https://code.visualstudio.com/docs/debugtest/debugging), [Tsung configuration](https://tsung.readthedocs.io/en/stable/conf-client-server.html), [Tsung command line](https://tsung.readthedocs.io/en/stable/installation.html#running).



## 10. Debug the real Python services

For concurrent components, open each with `Develop.ps1 -Action Open -HostAlias <alias> -Component <component> -Mode Debug -NewWindow` (replace the placeholders). Start the root receiver first, then its cluster receiver, then the worker. Existing tracked peer debug sessions are preserved by later F5 preparations. Keep startup APIs available until registration finishes. Use a receiver breakpoint in each process; F11 cannot step across a server boundary. The three HALO routing classes and their exact breakpoint walkthrough belong to the companion network project, not this project.

Open the intended host/component with `Develop.ps1`. Choose its ordinary Debug profile, place a breakpoint in the existing startup code or the relevant API/MQTT handler, then press F5. No temporary function or sample payload needs to be added. Inspect the actual request, deployment or resource data received by that process. Use F10/F11/Shift+F11 to step and F5 to continue.

Application requests come from the real load-generator server as described in section 7. Core controllers process orchestration messages; they do not handle every application's HTTP request. Choose a handler matching the real event being investigated. Ctrl+Shift+F5 rebuilds and starts the selected Debug/Release profile after edits. Shift+F5 stops a real debugger and restores Release.

## 11. Debug the real Go processes

Use the existing `nodeengined`, `root_scheduler` or `cluster_scheduler` Debug profile on the corresponding host. For the scheduler's existing class contract, follow `scheduler/cmd/tasks.go` (`activeScheduler`) and `scheduler/calculate/scheduling.go` (`algorithm.Calculate`). Placement runs for real deployment/scheduling events, not each HTTP load request. NetManager's traffic-selection classes belong to the companion network repository.

Set breakpoints in executable statements, save the remote source and press F5. Inspect variables after their assignment executes. Program output is available in Debug Console and the live service log terminal. Choose Release for normal execution or load measurements. The launcher offers no standalone practice program or fabricated algorithm input.

## 12. Algorithm classes and reboot checks

The [existing placement interface](../scheduler/calculate/schedulers/placement) remains unchanged. Add implementations through that contract and debug them in their real process. This project has no new algorithm fixture or sample candidate list. Historical verification records describe earlier revisions; they do not supply runtime input.

Before a server reboot, stop an active real-component debugger with Shift+F5 and wait for its restore task. After reboot, allow root and cluster initialization and worker registration to finish. From the appropriate remote host, check:

```bash
# Root/cluster controller:
docker ps -a --format 'table {{.Names}}\t{{.Status}}'

# Worker:
systemctl is-active nodeengine netmanager
```

Run the existing project launcher again and reuse the saved password. Cached Go, Delve, Python environments, VS Code Server and extensions remain installed. Use `Provision` for a new/unprepared host rather than routine restarts. F5 rebuilds/deploys the selected component; it does not reboot Linux. If an interrupted debug session needs recovery, use the owning component's restore helper from section 9. Do not clear MongoDB to recover a debugging session.

Source redeployment requires the normal MongoDB, Redis and MQTT dependencies. Their intended long-running containers need an `always` or `unless-stopped` restart policy for host reboots. If an intended base container is stopped or still Created, inspect it and start that existing container without recreating its data/volumes. Stopped `.before-oak-*` containers are intentional backups; leave them stopped.

The old lab unit `oakestra-lab.service` must stay disabled in source development mode. Its `oak-boot` script can replay the stock installer about two minutes after boot, stop databases and conflict with source containers. `Provision` recognizes and disables this specific legacy unit, recording its previous state under `~/.cache/oakestra-debug/legacy-boot/`; other services are left alone. Source containers and worker systemd units provide automatic startup. Do not run the stock installer over this environment.

For load generation, use section 7 to start a new Tsung/tmux run and fetch its results after the host returns.

## 13. HALO measurement coding and breakpoints

Core owns one `HaloTelemetry` class in `go_node_engine/balancing/halo_telemetry.go`.
It collects CPU, requests, optional queue data and host pings into one report. It does not
implement the root/cluster routing optimizers or replace placement algorithms.
The [Core contract](../load-balancing-docs/skeleton-implementation-low-level.md)
defines every provider and outgoing field. For the three routing debuggers,
use the companion Net manual's section 10.

Open this project on a worker and select its actual NodeEngine profile:

```powershell
& .\debug-guide\Develop.ps1 -HostAlias oak-worker-a1 -Component nodeengined -Mode Debug -NewWindow
```

Save, set a breakpoint and press F5. Use the matching Release profile for normal
execution. Ctrl+Shift+F5 / OAK: Rebuild and Run Again performs a fresh build and
run after edits; F5 while paused only continues. Go compile errors stop before
replacement. Data-dependent/runtime errors still require actual debugging.

| Event / method | Executable breakpoint | Inspect |
|---|---|---|
| Periodic collector / `Collect` | [go_node_engine/balancing/halo_telemetry.go:129](../go_node_engine/balancing/halo_telemetry.go#L129) | `collector.previous`, current snapshots, output `window` after assignment |
| Consistent differencing / `windowDelta` | [go_node_engine/balancing/halo_telemetry.go:290](../go_node_engine/balancing/halo_telemetry.go#L290) | `previous`, `current`, `duration`, allocation revision and provider epoch |
| Actual provider read / `readHALOProvider` | [go_node_engine/virtualization/internal/containerd/HALOMetrics.go:232](../go_node_engine/virtualization/internal/containerd/HALOMetrics.go#L232) | container `pid`, provider path, freshness and explicit fields |
| CPU verification / `readHALOCgroup` | [go_node_engine/virtualization/internal/containerd/HALOMetrics.go:337](../go_node_engine/virtualization/internal/containerd/HALOMetrics.go#L337) | whole-container usage, quota, cpuset and aggregate ancestor budget |
| Probe-target receive / `ApplyTargets` | [go_node_engine/balancing/halo_telemetry.go:227](../go_node_engine/balancing/halo_telemetry.go#L227) | `update.Probes`, epoch, sequence and expiry |
| Actual ICMP / `pingHost` | [go_node_engine/balancing/halo_telemetry.go:513](../go_node_engine/balancing/halo_telemetry.go#L513) | `host`, parsed destination, returned RTT/error |
| Combined upward send / `SendToCluster` | [go_node_engine/balancing/halo_telemetry.go:180](../go_node_engine/balancing/halo_telemetry.go#L180) | `window.Instances`, `window.Sources`, `window.Paths`. F11 enters the MQTT adapter. |
| Upward MQTT send / `ReportHALOTelemetry` | [go_node_engine/mqtt/HALOTelemetry.go:17](../go_node_engine/mqtt/HALOTelemetry.go#L17) | `window`, serialized payload, delivery result |

The same class owns the independent ping cycle (`PingInterval`, default 30
seconds) and the five-second report cycle (`Interval`). Put a breakpoint in
`ApplyTargets` to see the cluster's host list, `pingHost` for an actual probe,
and `SendToCluster` to inspect the complete window before MQTT. Missing or
failed probes never become zero RTTs. NetManager only consumes the weight rows.
The old jobs collector and model telemetry file were moved into `balancing`.
Probes start when the cluster has observed a real caller and sends its target
list. A worker with no targets does not probe arbitrary servers; use the real
instrumented gateway workload to reach these breakpoints.

The first snapshot is only a baseline. To reach the provider/capacity path,
deploy a native containerd service with a positive integer `Vcpus` and existing
`Env` entry `HALO_OBSERVATIONS_PATH=/run/halo/observations.json`, and have that
application atomically write real cumulative counters. Without an instrumented
container the collector still runs, but no CPU/request window is fabricated.
The Net project's archived HTTP test and Tsung walkthrough provide a real
workload. Do not add sample fields to runtime reports merely to trigger a
breakpoint.

Start the NodeEngine debugger **before deploying that test application**. The
original containerd runtime cleans its Oakestra containers during initialization,
and its normal shutdown undeploys tracked containers. A NodeEngine restart can
therefore remove the previous test container; this behavior was already present
and is not changed by HALO. Deploy a fresh test instance through the normal API
after startup, warm it with actual requests, and let two snapshots reach the
collector. Delete the test application before stopping that debugger. NetManager
and the network-controller class tests use their separate process workflows.
The helper refreshes NetManager on that worker during NodeEngine preparation,
restoration and explicit Release, clearing stale port mappings left by an abrupt
debuggee termination. This does not change the production runtime's lifecycle.

For a small coding test, add temporary logging of `window.Sequence` and
`len(window.Instances)` after collection, rebuild with the project rerun command,
and inspect the real values. F10/F11/Shift+F11 step within this process. Use
another worker if NetManager must also be under Go debugging; each worker's
development helper has one selected target owner. Stop restores Release and
live program output remains in Debug Console/service log terminals.

| Core production files | Purpose |
|---|---|
| `go_node_engine/balancing/types.go` | Optional runtime capability and populated cumulative/window DTOs. |
| `go_node_engine/balancing/halo_telemetry.go` | One telemetry class: CPU/request/queue windows, independent pings, baselines and bounded publication. |
| `go_node_engine/mqtt/HALOTelemetry.go`, `mqtt/MqttClient.go` | Existing MQTT client: one report publisher, probe-target receiver, connectivity/timeout guards. |
| `go_node_engine/virtualization/RuntimeDispatcher.go` | Read only initialized, compatible runtimes. |
| `go_node_engine/virtualization/internal/containerd/HALOMetrics.go` | Opt-in quota admission, parent-budget checks and actual provider/cgroup reads. |
| `go_node_engine/virtualization/internal/containerd/ContainersManagement.go` | Minimal optional reserve/release and CPU-quota deployment hook. |
| `go_node_engine/internal/daemon/nodeengined.go` | Start collection after worker identity/MQTT initialization. |
| Dedicated Go regression sources, removed after verification | External test copies cover counter reset, missing fields, allocation, queue/source accounting and callback failures. |

The general service/resource structs, databases, Core manager APIs and placement
scheduler algorithms are unchanged. Legacy two-second resource monitoring stays
separate. The debug helper changes are `manager.py`, `lab-run.py`, `worker.py`
under `debug-guide/helpers/linux`; their regression sources now live outside the code repository. They are
committed separately from production code. `SKILLS/troubleshoot-oakestra.md`
tracks the new optional measurement failure modes.

The [dated verification record](reports/halo-verification-2026-12-08.json)
distinguishes real-server checks, isolated tests and limitations. Unsupported
runtimes and uninstrumented services do not get substitute data. Cold services
need real calibration; quotas cannot guarantee hypervisor supply, maximum
wall-clock throughput or a reduction in P95/P99. No extra installation is
required for a normal cached run on the already prepared lab.

The dated verification includes 26 debug-helper tests for this project, Linux
NodeEngine builds and the balancing/containerd test packages. A fresh real HTTP test
instance reached `windowDelta` under Delve, with positive CPU and processing
deltas and an unchanged allocation revision; F10 advanced inside that method.
The same test completed through the normal API/load-generator workflow and Stop
restored Release. Explicit NodeEngine Release reruns were checked on all workers.
The companion routing and VS Code command checks are separated in the report;
they are not new placement implementations in this project.

The 9 December Windows fix changes only `Develop.ps1`, the Windows SSH adapter,
the local development-control extension and this project's workspace template.
It flushes short SSH input while stdin remains open, refreshes the cached adapter
when its source changes, handles simultaneous Stop/cleanup failures and resolves
Release credentials directly through the saved-password command. It changes no
Core production class, placement factory, network protocol, database or server
authentication.

The separate Linux helper fix rechecks peer ownership under the existing
manager/worker locks and during peer health waits. A peer that enters Debug
during preparation is preserved. Explicit Debug/Release still refuses to take
over the same owned target; interrupted/untracked manager states still require
restore. No new lock service, listener or deployment protocol is introduced.

### Verification on 10 December 2026

The [verification record](reports/halo-verification-2026-12-08.json) lists the
tested revisions and results. Regression fixtures and temporary test services
are stored outside the code repositories.

| Check | Result |
|---|---|
| Backend Debug and Release | 21 baseline workflows passed for this project. Two affected workflows passed again with the fixes. |
| VS Code 1.149.1 | All 10 editor cases for this project passed, including fresh Go and Python Debug and Release runs and stepping. |
| Windows launcher and validation | Across both projects, 44 launcher cases included 12 parallel pairs. The 34 invalid-source cases failed before service replacement. |
| Breakpoints and output | Conditional and hit-count breakpoints, logpoints, threads, invalid Watch input, exceptions, stdout and stderr were checked. |
| Tsung | Both launchers created, uploaded and ran a workload, fetched results, and checked active Stop and overlap handling. |
| NodeEngine suite | 93 other NodeEngine cases and the balancing race check passed. See the CrosVM result below. |
| Final lab state | All 28 Release components were running across eight hosts. |

The first Core editor run after the VS Code update stopped before any build.
The matching server cache was prepared, then the full 10-case editor run passed.
NodeEngine's CrosVM `TestFetchImage` still reports `no kernel found`, including
on the unchanged baseline revision. The fixture pulls a base Alpine image,
and the VM loader requires a kernel.

The 9 December record covers the earlier eight-host reboot and the Debug and
Release checks that followed it. The results here cover deployment and
routing behavior. Latency improvement remains a separate measurement.

The subsequent debugger stress entry in the verification record covers
overlapping launches, workspace and log-viewer concurrency, Go and Python
editor reruns, invalid-build rejection, and recovery after an interrupted
worker debugger. The 11 December recovery recheck used temporary worker
processes on the lab to exercise missing attach, a live pause beyond the
attach window, termination, and an invalid console record.
