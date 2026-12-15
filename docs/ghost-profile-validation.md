# Ghost Profile validation matrix

Date: 2026-12-15
Tracking: [issue #38](https://github.com/amin-sh3532/portable-tailscale-runtime/issues/38), [draft PR #42](https://github.com/amin-sh3532/portable-tailscale-runtime/pull/42)

## Scope and safety boundary

All physical checks below used isolated test runtimes and temporary test state. The published `v0.2.0` artifacts, production Altare runtime/state, production True Vale runtime/state, tailnet ACLs, host resolver configuration, host routes, and reboot state were not changed. No public Funnel endpoint was enabled. A test that would expose a service publicly is not inferred to pass merely because the CLI command is available.

This profile is about ordinary resource efficiency, least privilege, lifecycle correctness, and host isolation. It does not attempt to conceal process/network identity, evade monitoring, or bypass provider policy.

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
| Altare inotify | Intermittent `inotify_init1: EMFILE` reproduced despite high `RLIMIT_NOFILE`; tracked in #45. Later raw probes sometimes passed. No host quota/sysctl was changed. |
| ARM64 | Both profile artifacts cross-built and ELF-checked; ARM64 runtime execution was not performed on these AMD64 hosts. |

## Remaining acceptance gaps

- Run a longer, repeated idle/active soak and establish a resource budget only after accounting variance is understood, especially for PRoot wrapper RSS/PSS.
- Obtain an independent, attributable memory measurement for the Altare wrapper (the current PRoot procfs value is invalid; container-wide cgroup usage is shared).
- Execute the runtime compatibility/lifecycle matrix on actual ARM64 hardware or an appropriate ARM64 runtime environment; current evidence is cross-build/ELF validation only.
- Keep policy-limited Serve reachability, ordinary Altare OS MagicDNS, and Funnel exposure classified as INCONCLUSIVE / NOT RUN rather than marking them PASS.

The existing v0.2.0 baseline remains unchanged. This matrix does not authorize production rollout, release publication, tailnet policy changes, public exposure, or production restarts.

## Post-workload health check

After the active and idle samples, the official embedded CLI reported `BackendState=Running` and 15 peers for both isolated nodes. A final SOCKS5 HTTPS request to `api.ipify.org` succeeded on both; each returned the selected True Vale Exit Node egress IP `67.213.121.191`. Both test runtimes remained online. This check did not alter either runtime's configuration.
