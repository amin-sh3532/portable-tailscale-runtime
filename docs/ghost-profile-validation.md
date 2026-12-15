# Ghost Profile validation matrix

Date: 2026-12-15
Tracking: [issue #38](https://github.com/amin-sh3532/portable-tailscale-runtime/issues/38), [draft PR #42](https://github.com/amin-sh3532/portable-tailscale-runtime/pull/42)

## Scope and safety boundary

All physical checks below used isolated test runtimes and temporary test state. The published `v0.2.0` artifacts, production Altare runtime/state, production True Vale runtime/state, tailnet ACLs, host resolver configuration, host routes, and reboot state were not changed. No public Funnel endpoint was enabled. A test that would expose a service publicly is not inferred to pass merely because the CLI command is available.

This profile is about ordinary resource efficiency, least privilege, lifecycle correctness, and host isolation. It does not attempt to conceal process/network identity, evade monitoring, or bypass provider policy.

## Current owner-approved acceptance scope — 2026-12-15

This section supersedes older acceptance-gap lists in this document where they conflict. The active workstream is **Ghost Profile only**.

- Do not require physical ARM64 runtime execution: no ARM64 hardware is available. AMD64/ARM64 cross-build and ELF checks remain build evidence only.
- Do not repeat SSH, Exit Node advertise/consume, or official Tailscale CLI/daemon interoperability tests. The project owner confirms these have already passed around 100 times. Re-run only if a Ghost Profile code change directly affects one of those paths or a regression is observed.
- Do not expand this work into Altare OS-wide MagicDNS, host/Docker resolver integration, Funnel exposure, ACL changes, or host route changes.
- Remaining Ghost Profile work is limited to footprint/idle-vs-active behavior, lifecycle and crash recovery, private state/HOME/XDG/log/cache/socket isolation, duplicate-start/lock behavior, and accurate least-privilege/profile semantics.
- Updated-artifact execution under Altare PRoot was previously **INCONCLUSIVE** because the updated binary could not be delivered. A narrowly scoped attempt to build or otherwise run the current branch artifact there is justified; if the environment prevents it, retain the limitation rather than changing ACLs or production state.
- PRoot wrapper RSS/PSS is invalid in the current procfs view. Never combine it with daemon PSS or claim a total runtime memory figure. Longer soak and independent memory accounting remain non-blocking evidence improvements, not permission to repeat already-recorded tests without a specific reason.

All future test executions must be recorded individually in issue #38 under the append-only anti-duplication ledger.

## Physical runtime identity

The active-load tests in this document ran against the following already-enrolled isolated test nodes. These are exact test artifacts, not claims about the newest PR build artifacts.

| Field | True Vale test runtime | Altare test runtime |
|---|---|---|
| Profile | `peercred` | `single-user` / PRoot |
| Wrapper version output | `0.3.0-rc1` | `pr47-env-scrub` |
| Tailscale / Go | `v1.106.5` / `go1.27.4` | `v1.106.5` / `go1.27.4` |
| OS / architecture | Linux x86_64, kernel `6.18.0+` | Linux x86_64, Debian kernel `6.12.118+` |
| Runtime UID:GID | `999:988` | `988:988` (kernel-mapped PRoot identity) |
| `CapEff` / `NoNewPrivs` | `0` / `0` | `0` / `1` |
| Wrapper SHA-256 | `7ab0f89a66ce46f969a69d05b59df93230f552006511bfcc2de8eba3da781aa7` | `60d3ee979f3f6b10d4dbb8efa8f353c1c7b0e9fa6661318900cbe9719b7423d5` |
| Embedded daemon SHA-256 | `14aac7ee0aca27644d8276c6c18b87c1e0303441023ed254dda5e93d64f077d9` | `59631b85b0d1481dbe9eb5eba011209c28eebfb5faa00444a61f0a3204a67718` |
| Selected `github.com/pkg/sftp` | `v1.13.11` (pre-#37 security override) | `v1.13.11` (pre-#37 security override) |

Both daemons were AMD64 and ran in userspace-networking mode. The test daemons above predate the later PR change that selects `github.com/pkg/sftp v1.13.13`; the active proxy benchmark is therefore profile/runtime evidence, not an SFTP v1.13.13 test. The latest branch build separately selects v1.13.13 and has its own local build and SFTP regression evidence recorded in the PR.

## Active proxy workload

Method, repeated three times on each runtime:

```sh
curl --max-time 20 --socks5-hostname 127.0.0.1:PORT -sS -o /dev/null -w '%{http_code}' 'https://speed.cloudflare.com/__down?bytes=65536'
```

Each round issued 24 requests with concurrency 4. Each response requested 65,536 bytes; all 72 requests per runtime returned HTTP 200 (4,718,592 response bytes requested per runtime across three rounds). The test exercised SOCKS5 remote-DNS and outbound HTTPS through the isolated runtime. It is a small controlled active workload, not a throughput or saturation benchmark.

### True Vale — peercred

Wrapper PID `44849`, daemon PID `44902`, SOCKS5 `127.0.0.1:10557`.

| Round | HTTP 200 | Wrapper PSS baseline/peak (KiB) | Daemon PSS baseline/peak/final (KiB) | CPU ticks | `/proc/io` read/write bytes |
|---:|---:|---:|---:|---:|---:|
| 1 | 24/24 | 57,824 / 57,824 | 44,708 / 45,388 / 45,500 | 5 | 0 / 0 |
| 2 | 24/24 | 57,824 / 57,824 | 45,500 / 45,648 / 45,648 | 3 | 0 / 0 |
| 3 | 24/24 | 57,824 / 57,824 | 45,648 / 45,804 / 45,804 | 5 | 0 / 0 |

A subsequent 15-second idle observation recorded 2 additional CPU ticks and zero `/proc/io` read/write-byte delta. Wrapper PSS remained 57,824 KiB; daemon PSS changed from 47,720 to 48,056 KiB during that interval. These values are process snapshots, not a statistically sampled memory envelope.

A separate 60-second idle recheck recorded wrapper PSS/RSS `57,824/57,832 KiB` and daemon PSS/RSS decreasing from `48,160/48,168 KiB` to `41,184/41,192 KiB`; CPU delta was 2 ticks, storage read/write deltas were 0/0 bytes, and thread/FD counts remained 9/7 for the wrapper and 10/25 for the daemon. The post-load daemon memory reduction is consistent with retained heap being reclaimed during idle, but this remains a single sample.

### Altare — single-user / PRoot

Wrapper PID `45216`, daemon PID `45226`, SOCKS5 `127.0.0.1:10555`.

| Round | HTTP 200 | Wrapper PSS (KiB) | Daemon PSS baseline/peak/final (KiB) | CPU ticks | `/proc/io` read/write bytes |
|---:|---:|---:|---:|---:|---:|
| 1 | 24/24 | 148* | 33,156 / 34,652 / 34,772 | 32 | 16,384 / 4,096 |
| 2 | 24/24 | 148* | 34,772 / 35,772 / 35,772 | 29 | 12,288 / 0 |
| 3 | 24/24 | 148* | 35,772 / 36,872 / 36,892 | 31 | 16,384 / 0 |

A subsequent 15-second idle observation recorded 3 additional CPU ticks, zero read-byte delta, and 8,192 write bytes; daemon PSS changed from 36,908 to 37,200 KiB.

A separate 60-second idle recheck recorded daemon PSS/RSS stable at `31,268/31,276 KiB`, 3 CPU ticks, zero storage-read bytes, and 4,096 storage-write bytes; thread/FD counts remained 9/20 for the daemon. The wrapper still reported only 148 KiB PSS / 156 KiB RSS, so its memory figure remains invalid under this PRoot procfs view.

`*` PRoot `/proc` does not provide a credible wrapper RSS/PSS reading in this environment: the live Go wrapper reports `VmSize` about 1.3 GiB, 806 memory-map entries, and 7 threads, but only `VmRSS=156 KiB` / `Pss=148 KiB`. The daemon's own RSS/PSS is populated (for example `VmRSS` about 33 MiB after the first sample). Consequently, do not add the wrapper's 148 KiB to daemon PSS or claim a total-process memory figure for Altare from this procfs view. A cgroup-level value is shared with unrelated container processes and is not an attributable per-runtime measurement.

The daemon's observed PSS rose by about 3.7 MiB across the three small rounds and remained elevated during the following idle sample. This may be retained Go heap/cache or workload variation; it is not enough evidence to call a leak or to set a resource budget. A longer soak and an independent memory-accounting source are still needed.

`/proc/PID/io` read/write byte counters are storage I/O counters, not network-byte counters. The requested HTTPS response sizes above describe the workload; they are not derived from `/proc/io`.

## Compatibility evidence and boundaries

| Capability | Evidence / status |
|---|---|
| Official CLI interoperability | `status --json`, `ip -4`, `netcheck`, `dns status`, `serve status`, and `funnel status` responded against both isolated LocalAPI sockets. CLI response does not imply the corresponding service is externally reachable. |
| DERP / peer connectivity | True Vale to Altare MagicDNS FQDN passed 3/3 via DERP; Altare to True Vale Tailscale IP passed 3/3 via DERP. Direct-vs-DERP path is environment-dependent; do not infer direct WireGuard from `UDP=true`. |
| Exit Node | Altare selected True Vale as Exit Node. SOCKS5 and HTTP proxy egress matched True Vale public egress (`67.213.121.191`), while direct Altare host egress remained different (`88.211.218.115`). |
| SOCKS5 / HTTP proxy | Literal-IP and hostname requests passed in the documented test paths. Altare remote-DNS tests passed for public names and the True Vale MagicDNS peer through the proxy dial path. |
| DNS / MagicDNS | LocalAPI peer-map lookup and proxy remote-DNS work. Altare ordinary OS resolver still uses Docker `127.0.0.11` and does not resolve tailnet MagicDNS; tracked separately in #49. |
| SSH | Outbound and Altare single-user inbound Tailscale SSH passed in the isolated tests. Peercred inbound root switching and same-UID policy path have separate limitations tracked in #46; do not generalize this to every SSH target. |
| Serve | True Vale local Serve configuration plus loopback upstream returned HTTP 200 through its SOCKS5 path. Cross-node Serve access from Altare is policy-limited/inconclusive; no ACL changes were made. |
| Funnel | Not exercised. Enabling it would publicly expose the temporary test service and was not authorized. |
| Altare inotify | Kernel UID 988's host-wide `max_user_instances=128` quota is nearly/fully consumed; bounded diagnostic script added. Upstream watcher failure is best-effort and does not affect DNS forwarding. #45 resolved/documented; external host holders remain unobservable. |
| ARM64 | Both profile artifacts cross-built and ELF-checked; ARM64 runtime execution was not performed on these AMD64 hosts. |

## Current-branch single-user execution under Altare PRoot — 2026-12-15

### Build identity

The current runtime source at commit `56bc34e7ccff5cfdb0d3c600585881f6e325aed0` was fetched by exact GitHub ref and built locally on Altare. The documentation-only follow-up commit `35a7c31` does not change runtime code. Build environment: Linux AMD64, PRoot-visible UID 0 / kernel UID 988, `CapEff=0`, `NoNewPrivs=1`, Go `1.27.4`, Tailscale `v1.106.5`, `ts_omit_unixsocketidentity`, `CGO_ENABLED=0`.

| Artifact | SHA-256 |
|---|---|
| `portable-ts` single-user AMD64 wrapper | `fbb3ee1ed1babba7db234feea2a76362934f3d3fecac22ac4f85c6bc5fd352a9` |
| Embedded `tailscaled` | `6fcefea294c2dbced7475854762983fe1a02701e1116e0b493ffcc9131cab7b5` |
| Embedded `tailscale` CLI | `71b12bee53044f46980f415b56a904d356a5a553358f0f02f396d09b37bae5ee` |

The build completed successfully (442.82 seconds). The wrapper reported `portable-ts ghost-altare-20261215 (Tailscale 1.106.5; profile=single-user)` and `file` identified a statically linked Linux x86-64 ELF. This is an actual AMD64 build, not a cross-build.

### GHOST-20261215-001 — startup, isolation, idle footprint, shutdown and restart

The previous isolated Altare runtime was gracefully stopped before replacing its extracted daemon. Its state hash was unchanged across that stop (`691b4332d5e1b7c036434cf5f2f425d9a11bfff239df3980c85860740327f0e2`) and its LocalAPI socket was removed. The current-branch wrapper then started against the same isolated state and socket; log output showed `Switching ipn state Starting -> Running` and the existing node `pt-e2e-altare-20261214.tail57d500.ts.net`. No SSH, Exit Node, peer connectivity, or general official CLI tests were run.

Observed runtime: wrapper PID `53466`, daemon PID `53476`; both kernel UID 988. The daemon received only the private runtime paths:

- `HOME`, `STATE_DIRECTORY`, and `TS_LOGS_DIR` = `/tmp/portable-ts-physical-altare/state`.
- `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_STATE_HOME`, and `XDG_RUNTIME_DIR` = the corresponding private subdirectories under that state directory.
- State root and all five private XDG directories were mode `0700`. LocalAPI socket was mode `0600`; state lock and socket lock files were regular files mode `0600`.
- The daemon's open file descriptors were limited to the configured private state, configured socket-lock location, and kernel control files; no host HOME/XDG/log path was observed.

A single 60.27-second idle sample on this updated artifact recorded:

| Process | CPU tick delta | `/proc/io` read delta | `/proc/io` write delta | PSS/RSS at start → end | Threads / FDs |
|---|---:|---:|---:|---:|---:|
| Wrapper | 0 | 0 bytes | 0 bytes | 57,580/57,596 → 57,581/57,596 KiB* | 7 / 9 |
| Daemon | 5 | 0 bytes | 4,096 bytes | 38,724/38,740 → 38,725/38,740 KiB | 8 / 20 |

`/proc/PID/io` counters are storage I/O, not network traffic. `*` This run's wrapper `VmRSS` and `smaps_rollup` RSS agreed and showed 30 mappings, unlike the previously observed anomalous PRoot wrapper reading (156 KiB RSS / 148 KiB PSS with 806 mappings). However, no independent attributable memory source was obtained; do not use this one wrapper sample to set a memory budget or claim the prior PRoot measurement issue is fully resolved. The daemon's own RSS/PSS sample is reported separately. This is one idle observation, not a long-term guarantee.

The current artifact was gracefully stopped: wrapper and daemon exited, LocalAPI socket was removed, and the state hash remained exactly `691b4332d5e1b7c036434cf5f2f425d9a11bfff239df3980c85860740327f0e2`. It was then restarted once with the same state and socket. The restart reacquired both mode-0600 locks, restored the mode-0600 socket, and logs again showed the existing node transition to `Running`; state hash remained unchanged. The final isolated runtime was intentionally left running as wrapper PID `53794` and daemon PID `53804`.

Altare emitted the already-known `inotify_init1: too many open files` / `dns.noopManager` and UDP buffer `operation not permitted` warnings. No DNS test or configuration change was made; these are existing PRoot/host constraints, not evidence of a Ghost Profile regression.

### GHOST-20261215-002 — duplicate-start exclusion

With the updated artifact running as PIDs `53466/53476`, exactly one competing wrapper was started against the same state and socket. It exited 1 in approximately one second with `state directory is already in use by another portable-ts runtime: resource temporarily unavailable`. The original wrapper and daemon remained alive with the same PIDs, and the original wrapper still had exactly the same single daemon child (`53476`). Process inspection found exactly one daemon using the isolated state path. No preferences were queried or changed. This validates the wrapper-level state lock in the Altare PRoot environment; it does not repeat the prior True Vale peercred race test.

No production `/opt/altare-node` binary or state, host DNS, ACL, route, public Funnel, or stable `v0.2.0` artifact was changed.

### GHOST-20261215-003 — five-minute idle soak

On the same updated Altare artifact (wrapper PID `53794`, daemon PID `53804`), a single 301.17-second idle soak ran from 04:03:19 to 04:08:20 UTC with samples every 60 seconds and no network workload.

| UTC | Wrapper CPU ticks | Wrapper PSS/RSS KiB* | Daemon CPU ticks | Daemon PSS/RSS KiB | Daemon `/proc/io` read/write bytes |
|---|---:|---:|---:|---:|---:|
| 04:03:19 | 15 | 57,645 / 57,660 | 35 | 37,545 / 37,560 | 0 / 53,248 |
| 04:04:20 | 15 | 57,645 / 57,660 | 36 | 37,537 / 37,552 | 0 / 53,248 |
| 04:05:20 | 15 | 57,645 / 57,660 | 39 | 36,101 / 36,116 | 0 / 53,248 |
| 04:06:20 | 15 | 57,645 / 57,660 | 40 | 36,101 / 36,116 | 0 / 53,248 |
| 04:07:20 | 15 | 57,645 / 57,660 | 42 | 36,133 / 36,148 | 0 / 53,248 |
| 04:08:20 | 15 | 57,645 / 57,660 | 44 | 36,133 / 36,148 | 0 / 53,248 |

Over 301.17 seconds, wrapper CPU delta was 0 ticks and it recorded no storage I/O. Daemon CPU delta was 9 ticks, with zero storage reads and no additional storage writes. Wrapper remained at 8 threads / 9 FDs; daemon remained at 9 threads / 20 FDs. Daemon PSS/RSS fell by about 1.4 MiB early in the sample and then stayed within a 32 KiB band; no monotonic growth was observed. State SHA-256 remained unchanged at both ends: `691b4332d5e1b7c036434cf5f2f425d9a11bfff239df3980c85860740327f0e2`.

`/proc/PID/io` is storage I/O, not network traffic. `*` Wrapper PSS/RSS remain raw procfs observations only; no independent attributable measurement was obtained, so they are not accepted as a memory budget. This is a five-minute idle observation, not an overnight or active stress guarantee.

## Remaining Ghost Profile evidence gaps

These are the only remaining items to track for this workstream; do not treat older compatibility, DNS, ARM64, Serve/Funnel, or ACL notes elsewhere in this historical matrix as active Ghost Profile gates.

- A five-minute idle soak on the current artifact is complete. An overnight or active stress soak is non-blocking; existing active workload evidence is retained and will not be repeated without a relevant code change. Independent, attributable Altare wrapper memory accounting remains INCONCLUSIVE: raw PRoot procfs values are not accepted as a memory budget; daemon-only memory observations are reported separately.
- Keep the peercred (distinct kernel peer UID) and single-user (same-UID shared LocalAPI administrative capability) security contracts explicit. Do not describe the single-user profile as multi-user authorization or weaken peercred checks for convenience.

Already-recorded physical SSH, Exit Node, and official CLI interoperability results are accepted as baseline and are not to be repeated absent a directly relevant code change or observed regression.

The existing v0.2.0 baseline remains unchanged. This matrix does not authorize production rollout, release publication, tailnet policy changes, public exposure, or production restarts.

## Post-workload health check

After the active and idle samples, the official embedded CLI reported `BackendState=Running` and 15 peers for both isolated nodes. A final SOCKS5 HTTPS request to `api.ipify.org` succeeded on both; each returned the selected True Vale Exit Node egress IP `67.213.121.191`. Both test runtimes remained online. This check did not alter either runtime's configuration.

## Host-environment isolation and lifecycle hardening — 2026-12-15

### Private daemon environment

The physical inspection found that the isolated True Vale wrapper inherited the host service's `HOME=/var/lib/portable-ts`. The production service (PID 88) owned and held its own files there; the isolated test daemon's open log FDs were under its explicit `/tmp/portable-ts-physical-tv/state` directory. No production files were modified. Nevertheless, inheriting a host HOME/XDG layout was an unnecessary escape path if an upstream component ever fell back to user-directory storage.

The wrapper now constructs a dedicated daemon environment from the selected `--state-dir`:

- `HOME` and `TS_LOGS_DIR` point to the selected private state directory.
- `XDG_CONFIG_HOME`, `XDG_DATA_HOME`, `XDG_CACHE_HOME`, `XDG_STATE_HOME`, and `XDG_RUNTIME_DIR` point to private subdirectories under that state directory.
- Those directories are created with mode `0700`; host-provided XDG and log-directory values are overridden for the daemon. The interactive CLI child retains the invoking user's HOME so normal SSH client configuration remains available.
- `STATE_DIRECTORY` continues to point to the same selected state directory.

The unit test injects hostile host paths (`/host/config`, `/host/data`, `/host/cache`, `/host/state`, `/run/user/1000`, `/var/log/host`) and verifies none reach the daemon environment. Physical True Vale verification on the updated peercred artifact showed `HOME`, `STATE_DIRECTORY`, and `TS_LOGS_DIR` all equal `/tmp/portable-ts-physical-tv/state`; all five private XDG directories existed as `0700 portable-ts:portable-ts`. The production service's `/var/lib/portable-ts/state` log files remained held by PID 88, and the isolated daemon did not open them.

### Runtime ownership locks

A real duplicate-start probe against the previous build exposed a race: a second wrapper could see the first daemon's already-existing socket, mistakenly treat it as its own readiness signal, and apply its requested hostname/operator settings to the first daemon before its own child failed with `address already in use`. The probe changed only the isolated test node's hostname; it was immediately restored. No production node was affected.

The wrapper now takes two non-blocking advisory `flock` locks before extracting binaries or starting `tailscaled`:

- `state-dir/runtime.lock` prevents concurrent wrappers from sharing one state database.
- `<socket>.portable-ts.lock` prevents separate state directories from claiming the same LocalAPI socket.

Both lock files are mode `0600`. They intentionally persist as inert lock inodes; the kernel releases the lock on normal exit or process death, so a stale file does not prevent recovery. A duplicate-start physical test against the lifecycle-test build returned exit 1 in 18 ms with `resource temporarily unavailable`; repeats against the later artifacts returned exit 1 in 17 ms and 20 ms. In both tests the existing node's hostname, operator, and complete preferences JSON remained unchanged, and the original daemon stayed `Running` with 15 peers.

### Physical lifecycle checks on updated True Vale peercred build

Lifecycle-test artifact SHA-256: `4c38074679ad3ad127559efe201ea6942188a5576b955da573ca3adafc7b0103`. Latest artifact after default-state bootstrap, absolute-path normalization, and caller-HOME preservation: `e418a0a14a274e939f4689d449ae5b0c54ce76eb7be1c26f30ae0b30c433b5b1`.

| Test | Result |
|---|---|
| Graceful SIGTERM | PASS; wrapper and child exited in 106–108 ms in two runs. |
| Socket cleanup after graceful stop | PASS; LocalAPI socket removed. |
| Persistent state | PASS; `tailscaled.state` SHA-256 unchanged across graceful stop. |
| Stale Unix socket recovery | PASS; a deliberately unbound stale socket in a separate throwaway state/run directory was replaced by the new daemon; LocalAPI reached `NeedsLogin` (expected for the un-enrolled throwaway node), then clean shutdown removed the socket. Test directory was deleted. |
| Wrapper crash / child ownership | PASS; SIGKILL of the wrapper triggered the daemon's `Pdeathsig=SIGTERM`; child exited and socket disappeared. |
| Crash recovery | PASS; a second start reused the same throwaway state and reacquired both persistent lock files after the crash; graceful shutdown released both locks; throwaway directory was deleted. |
| Duplicate start | PASS with new locks; second wrapper rejected before daemon spawn or LocalAPI mutation; original runtime remained healthy. |
| Private runtime paths | PASS on True Vale; daemon HOME/logpolicy/XDG roots stayed inside the configured state directory. |

### Peer-credential authorization recheck

The updated True Vale socket is mode `0666`, so filesystem mode alone does not enforce the admin boundary. With temporary execute-only ACL entries on the isolated test socket's parent directory (removed during final cleanup; final audit confirmed the directory returned to mode `0750` with no named ACL entries):

- The configured `nobody` LocalAPI operator was allowed to change a test preference; the preference was restored to its original value afterward.
- A different unprivileged UID (`www-data`) was denied with `Access denied: checkprefs access denied`; the full preference JSON was byte-for-byte unchanged.

No tailnet ACL/policy was modified. This validates the distinction between the configured operator and an unrelated UID; it does not claim that every non-root UID is denied when explicitly configured as the operator.

### Updated active workload

On the final True Vale peercred artifact (`e418a0a1...`; enrolled runtime PIDs 91970/91980), the same three-round 24-request, concurrency-4, 64-KiB HTTPS workload returned 72/72 HTTP 200. Per-round CPU deltas were 6/6/7 ticks; storage read/write deltas were 0/0 bytes. Wrapper PSS stayed at 58,216 KiB; daemon PSS baseline/peak/final was 39,728/40,428/40,456 KiB, 40,456/41,060/41,112 KiB, and 41,112/41,552/41,552 KiB across the three rounds. A subsequent 60-second idle sample recorded 5 additional CPU ticks, zero storage read/write bytes, stable wrapper PSS/RSS of 58,216/58,224 KiB, and daemon PSS/RSS changing from 41,716/41,724 to 41,880/41,888 KiB. Thread/FD counts remained 8/9 for the wrapper and 9/25 for the daemon. These are controlled samples, not a long-term resource limit.

### Altare / PRoot status for this change

Altare's currently running isolated single-user PRoot runtime was restarted and verified healthy after the True Vale lifecycle work; its SOCKS5 Exit Node egress remained `67.213.121.191`, while direct host egress remained `88.211.218.115`. The updated single-user artifact was not deployed to Altare in this pass: Taildrop rejected transfer because the peer was owned by a different user, and Tailscale SSH policy did not authorize the required remote users. No ACL changes were requested or made. The updated wrapper's PRoot execution therefore remains INCONCLUSIVE pending an authorized artifact-delivery path. Earlier Altare primitive tests had already confirmed `flock` and directory `fsync` work under PRoot, but they do not substitute for running this exact updated artifact there.

### Default-state bootstrap regression check on latest artifact

The latest artifact (`e418a0a1...`) also fixes a subtle re-exec edge: after pinning `XDG_STATE_HOME` beneath the private runtime, the resolved default state path must be preserved across `exec` rather than recomputed from the newly pinned XDG path. `buildRunBootstrapEnv` now exports the resolved path as `PORTABLE_TS_STATE_DIR`, with unit coverage for HOME-derived, XDG-derived, and explicitly configured paths. The latest embedded AMD64 daemon was extracted from that artifact on a throwaway state and inspected with `go version -m`: SHA-256 `8f32d528685176145e4958fedc0bb46ec707930812c4792eac18a6b6daeb1d24`, Tailscale `v1.106.5`, `github.com/pkg/sftp v1.13.13`, and `github.com/kr/fs v0.1.0`. The extracted daemon and throwaway state were removed after inspection.

A physical no-`--state-dir` test on the final artifact injected `HOME=/var/lib/portable-ts`, host XDG paths, and `TS_LOGS_DIR=/var/log/host`. The supervisor retained the caller's HOME and host XDG values while `PORTABLE_TS_STATE_DIR` resolved to `/tmp/ghost-default-final-test/xdg-root/portable-ts`; daemon HOME/STATE_DIRECTORY/TS_LOGS_DIR all matched that private path. Private config/data/cache/runtime/xdg-state directories were mode `0700`; the un-enrolled throwaway daemon reached the expected `NeedsLogin` state, graceful shutdown removed its socket, and the entire throwaway directory was deleted. The latest artifact was then started on the enrolled True Vale test state: CLI reported `Running` with 15 peers and SOCKS5 egress `67.213.121.191`; another duplicate-start probe was rejected in 17 ms with preferences unchanged. A separate relative-state-path probe passed as well: `PORTABLE_TS_STATE_DIR=relative-state` resolved to the absolute `/tmp/ghost-relative-state-test/relative-state` across re-exec, daemon HOME/STATE_DIRECTORY/TS_LOGS_DIR matched it, the throwaway node reached `NeedsLogin`, and graceful shutdown plus directory cleanup passed. On the final artifact, an additional hostile-environment physical check showed the supervisor retained the caller's `HOME=/var/lib/portable-ts` and host XDG values, while the daemon received only the private runtime HOME/STATE_DIRECTORY/TS_LOGS_DIR under `/tmp/ghost-env-home-test/state`; private directories were `0700`, the throwaway daemon reached `NeedsLogin`, and cleanup passed. The final enrolled runtime (PIDs 91970/91980) passed a duplicate-start attempt in 20 ms with its full preferences unchanged and remained `Running` with 15 peers.

A temporary tailnet-only Serve endpoint was used while exploring an artifact transfer path, then reset. Final `serve status` was `{}` and `funnel status` reported `No serve config`; no Funnel/public endpoint was enabled. The local HTTP server was stopped. No production services/state, ACLs, host DNS/routes, or published `v0.2.0` artifacts were changed.

## Altare PRoot inotify quota investigation — 2026-12-15

### Repeatable, bounded diagnostic

Added [`scripts/probe-inotify-prroot.sh`](../scripts/probe-inotify-prroot.sh). It is read-only and intentionally bounded: 20 serial `inotify_init1` calls (closing each immediately), then at most two simultaneous instances. It reports both the process-visible UID and kernel `/proc` UID, UID map, `RLIMIT_NOFILE`, inotify sysctls, visible inotify FDs, Tailscale DNS status, direct resolver behavior, and optional SOCKS5/HTTP proxy hostname tests. It does not change sysctls, resolver files, ACLs, or daemon settings and does not attempt to exhaust the quota.

Example on Altare:

```sh
TS_CLI=/tmp/portable-ts-physical-altare/state/bin/1.106.5/amd64/tailscale \
TS_SOCKET=/tmp/portable-ts-physical-altare/run/tailscaled.sock \
SOCKS5_PROXY=127.0.0.1:10555 \
TS_HTTP_PROXY=http://127.0.0.1:10556 \
MAGICDNS_FQDN=pt-e2e-tv-20261214.tail57d500.ts.net \
scripts/probe-inotify-prroot.sh
```

### Effective quota boundary

Altare's PRoot process identity is virtualized: `id` inside PRoot reports UID 0, and `runuser -u nobody` reports UID 65534, but `/proc/PID/status` reports kernel UID 988 for both. The UID map is identity-mapped, and all observed processes (including `tailscaled`) have kernel UID:GID `988:988`. This is the identity against which the host kernel's per-real-UID inotify instance quota is charged.

Observed on Altare:

- `fs.inotify.max_user_instances=128`; `max_user_watches=1048576`; `max_queued_events=16384`.
- `RLIMIT_NOFILE=1073741816`; the daemon had 22 open FDs, so process FD exhaustion does not explain `EMFILE`.
- Only one inotify FD was visible in the container PID namespace, held by PID 108 (`tail -f /dev/null`); no inotify FD was visible in `tailscaled`.
- A bounded probe first found 20/20 serial opens successful, but only one simultaneous open available (the second returned errno 24 / `EMFILE`). A later repeat found 0/20 serial opens and 0 simultaneous opens available. This fluctuation is consistent with other host processes using the same kernel UID quota outside the container's visible PID namespace.
- `runuser -u nobody` still had kernel UID 988 and hit the same `EMFILE`; changing the PRoot-visible UID does not obtain a separate host quota.

The evidence identifies the effective boundary as the host-wide per-kernel-UID `max_user_instances` quota for UID 988, nearly or fully consumed by instances not visible from this PRoot PID namespace (or by concurrent host-side consumers). The exact external holder list cannot be enumerated from inside Altare; no claim is made about which provider processes own them.

As a comparison, True Vale's isolated test process running as kernel UID 999 (same configured `max_user_instances=128`) opened 16 simultaneous inotify instances successfully; the repeatable script opened two, and 15 inotify FDs were visible in its namespace. This is a cross-host comparison, not a same-host controlled experiment.

### DNS impact with the quota exhausted

On Altare, the daemon continued running. Source audit of pinned Tailscale 1.106.5 shows `feature/linuxdnsfight.watchFile` uses inotify only to watch the directory containing `resolv.conf` for external edits; `directManager.runFileWatcher` logs watcher setup failure and returns best-effort. It does not select `dns.noopManager`, change resolver selection, or disable DNS forwarding. Separately, `tailscale dns status` reported Tailscale DNS and MagicDNS enabled but no configured resolvers; the platform's system DNS configuration could not be read, and `/etc/resolv.conf` remained Docker's `127.0.0.11` stub. That OS MagicDNS limitation is tracked independently in #49.

- Direct OS lookup of public `example.com` succeeded through the Docker resolver.
- Direct OS lookup of the True Vale MagicDNS FQDN failed.
- SOCKS5 remote-DNS and HTTP-proxy hostname requests for both `api.ipify.org` and `example.com` returned HTTP 200.
- On True Vale, where inotify instances were available, `/etc/resolv.conf` pointed to `100.100.100.100` and the OS resolver successfully resolved Altare's MagicDNS FQDN.

Therefore, the inotify quota failure does not break proxy-side public hostname resolution or change the DNS manager. Its direct functional limitation is that the watcher cannot observe external edits to `resolv.conf` while no inotify instance is available. The observed OS MagicDNS failure is the separate Docker/PRoot resolver integration issue #49, not a consequence of this watcher failure. Public DNS through Docker and SOCKS5/HTTP proxy remote-DNS continue to work.

### Resolution and safety boundary

No wrapper workaround can create a separate kernel UID quota from inside PRoot when all apparent users map to host UID 988. Do not silently raise host-wide sysctls, kill unrelated host processes, or weaken isolation. A durable provider-side remedy would require allocating a distinct host UID with available inotify capacity or an explicit host quota adjustment; neither was attempted. Upstream `directManager.runFileWatcher` already handles watcher initialization failure as best-effort without aborting daemon startup. The bounded diagnostic script makes the quota condition reproducible; the external process holders remain outside Altare's visible PID namespace. Issue #45 is resolved as an identified/documented host-environment constraint; no portable-ts code change is required.

No production service/state, host resolver file, sysctl, tailnet ACL, or published artifact was changed during this investigation.

## Altare userspace MagicDNS and LocalAPI DNS query — 2026-12-15 (#49)

### Reproduced resolver split

- Altare has only `lo` and `eth0`; there is no TUN interface. `ip route get 100.100.100.100` selects the ordinary Docker/default-gateway route, not a Tailscale route.
- `/etc/resolv.conf` points at Docker's `127.0.0.11` stub. Public lookups through that stub work, but the True Vale MagicDNS FQDN does not resolve through `getent`/the OS resolver.
- `tailscale ping` can resolve the peer by short hostname and by the fully-qualified MagicDNS name with a trailing dot (peer-map match). The FQDN without a trailing dot falls through to the OS resolver and fails.
- The same MagicDNS FQDN resolves through Altare's SOCKS5 and HTTP proxy paths. A request to True Vale's PeerAPI over the proxy reached the peer and returned the expected HTTP 403 at the unauthenticated root path; this confirms name resolution and peer connectivity, not an application authorization success.

### Internal resolver is healthy

Pinned Tailscale 1.106.5 exposes LocalAPI `GET /localapi/v0/dns-query?name=...&type=A|AAAA`. Upstream source explicitly describes this endpoint as intended for debugging/testing and requires LocalAPI write permission for privacy. It returns a JSON object containing a complete wire-format DNS response and the selected upstream resolver(s).

During the investigation, a temporary read-only probe of that endpoint was used and returned the expected answers. The probe was a one-off diagnostic only; it is not shipped with the runtime because LocalAPI `dns-query` is a debug/testing endpoint and issue #49 was closed as `not_planned`.

- Altare single-user runtime: A query for True Vale MagicDNS returned `100.127.8.123`; A/AAAA queries for `example.com` returned public answers. The response identified the True Vale PeerAPI DoH resolver `http://100.127.8.123:54467/dns-query`.
- True Vale peercred runtime: the same query was run as the configured `nobody` operator (with a temporary execute-only ACL on the isolated socket parent, removed during final cleanup); it returned Altare MagicDNS A `100.113.197.117` and the configured public upstream resolvers.

A temporary Python UDP bridge prototype on `127.0.0.1:5353` translated DNS A/AAAA requests to the LocalAPI endpoint and successfully returned the MagicDNS A record and public A/AAAA answers. The prototype was stopped and removed. It did not alter `/etc/resolv.conf` or listen on port 53.

### What remains unsolved

The daemon's internal resolver and PeerAPI DNS path work; the failure is wiring ordinary OS resolver requests into that resolver in userspace-networking mode. The LocalAPI `dns-query` endpoint is explicitly a debug/testing API, not a documented production DNS transport, so the probe is not being promoted into a production dependency without further validation.

A local bridge can safely listen on a dedicated loopback port (for example `127.0.0.1:5353`) for applications that support a custom DNS server. That alone does not change the system resolver, which reads Docker's `127.0.0.11` stub and expects port 53. Making all ordinary applications use the bridge would require one of: a private resolver-file overlay for processes launched through an additional namespace/PRoot layer; host/container resolver configuration; or interception of the shared Docker DNS address. The latter two are not authorized, and Altare has no `proot` executable or available mount namespace capability for a private overlay in this test environment.

No listener was started on `127.0.0.11:53`, `127.0.0.1:53`, or any shared DNS address; no host resolver file, Docker DNS config, tailnet ACL, persistent filesystem ACL, route, or sysctl was changed. The dedicated-port prototype was stopped. Issue #49 was closed as `not_planned` on 2026-12-15. Ordinary OS MagicDNS remains unavailable in this Altare PRoot environment; the supported proxy-side DNS path remains functional.


### Temporary socket-parent ACL cleanup verification — 2026-12-15

The temporary `nobody` and `www-data` execute-only ACL entries used for peercred/LocalAPI tests were not removed by the first ACL-restore helper (the saved `getfacl -cp` snapshot omitted the path header needed by `setfacl --restore`). A final audit detected the named entries; they were explicitly removed with `setfacl -x`. The True Vale isolated test socket parent is now back to its original `0750 portable-ts:portable-ts` mode, with only owner/group/other ACL entries. The LocalAPI socket remains mode `0666`; the test runtime is `Running` with 15 peers. No tailnet ACL or production path was changed.
