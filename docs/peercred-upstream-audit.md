# Upstream Unix-socket identity audit (Tailscale 1.106.5)

Date: 2026-12-14
Binary: Linux AMD64 upstream `tailscaled` 1.106.5
Reverse-engineering tool: REA 6.9.0; Ghidra 12.2
Scope: the 31 upstream symbols absent from the `ts_omit_unixsocketidentity` single-user build.

## Executive result

- REA extracted evidence for **31/31 functions** from the official upstream binary. Each row is marked `PASS` in the audit inventory.
- The peercred daemon embedded in the current peercred test runtime is **byte-for-byte identical** to the official peercred binary used for the REA pass:
  `8ca89f0b1ddaf6c308d6c18f424ac5774a34aa3582c6b7fe4e65743f3d0f2689`.
  Therefore, the REA addresses and instruction bodies apply directly to the embedded peercred daemon.
- The 31 symbols are **not 31 independent Linux features**. They combine Linux Unix-socket peer-credential authorization with a larger Windows multi-user/profile-management implementation.
- On Linux, the security-critical path is `SO_PEERCRED → ConnIdentity → IsReadonlyConn / connIsLocalAdmin → LocalAPI permissions`.
- Ghidra's Go 1.27.4 type recovery is marked untested and its pseudocode contains unknown calling-convention warnings. We use REA assembly, function bodies, caller/callee evidence, and the matching Go 1.106.5 source as the semantic basis; pseudocode alone is not treated as proof.

## Linux peer-credential path

1. `peercred.init.0` installs `getLinux` as the package implementation.
2. `getLinux` accepts `*net.UnixConn`; TCP and other connection types return `ErrUnsupportedConnType`.
3. `getUnix` obtains `SyscallConn`, runs `unix.GetsockoptUcred(fd, SOL_SOCKET, SO_PEERCRED)` inside `RawConn.Control`, and returns the peer PID and UID as decimal strings.
4. `GetConnIdentity` stores the credentials and PID in `ConnIdentity`; unsupported peer-credential platforms may return an identity with no credentials, while other errors reject identity creation.
5. `ConnIdentity.IsReadonlyConn` is the primary Linux LocalAPI read/write gate:
   - missing credentials or unknown UID: read-only;
   - UID 0: read/write;
   - the daemon's own UID when the daemon itself is non-root: read/write;
   - the configured operator UID: read/write;
   - other Linux UIDs: read-only (Linux has no default admin-group shortcut in `isLocalAdmin`).
6. `ipnserver.connIsLocalAdmin` independently treats only UID 0 as local admin when Unix socket identity support is enabled. The operator is **not** local admin, so root-only operations such as filesystem Serve remain denied.

The actual true-vale E2E verified the important boundary: the daemon UID and configured operator could write; an unrelated UID sharing the socket's supplementary group was denied; the operator received HTTP 401 for a root-only filesystem Serve operation.

## Windows multi-user/profile path

These symbols are part of the same upstream build feature but are not an active Linux multi-user model:

- `ConnIdentity.WindowsUserID()` returns an empty ID on non-Windows production builds.
- `LocalBackend.CheckIPNConnectionAllowed` documents that it is currently used only on Windows; with no current profile user ID it allows the connection.
- `SetCurrentUser` and the foreground/background profile switching path maintain the Windows current-user/profile model.
- `DetermineBackgroundProfile` is documented as Windows-only.
- `DefaultUserProfile` selects a profile by user ID; that per-user selection is not used by the Linux path.
- `addActiveHTTPRequest` still tracks requests when Unix identity support is present, but the Windows-style user-conflict comparison uses `Actor.UserID()`, which is empty on Linux. Thus it is not the Linux per-UID authorization boundary.
- `blockWhileIdentityInUse`, its closure/defer wrappers, `inUseOtherUserError`, and `InUseOtherUserIPNStream` implement the multi-user conflict/wait/notification path; they are not the Linux peer-UID access check.

## The 31 REA targets

| # | Function | Linux role |
|---:|---|---|
| 01 | `github.com/tailscale/peercred.(*Creds).PID` | Returns peer PID; active |
| 02 | `github.com/tailscale/peercred.(*Creds).UserID` | Returns peer UID; active |
| 03 | `github.com/tailscale/peercred.getLinux` | Accepts Unix connections; active |
| 04 | `github.com/tailscale/peercred.getUnix` | Reads SO_PEERCRED; active |
| 05 | `github.com/tailscale/peercred.getUnix.func1` | RawConn callback for getsockopt; active |
| 06 | `github.com/tailscale/peercred.init.0` | Installs Linux getter; active |
| 07 | `golang.org/x/sys/unix.GetsockoptUcred` | SO_PEERCRED syscall wrapper; active |
| 08 | `tailscale.com/ipn/ipnauth.GetConnIdentity` | Builds connection identity; active |
| 09 | `tailscale.com/ipn/ipnauth.isLocalAdmin` | Admin-group fallback; Linux returns no-admin-group error |
| 10 | `tailscale.com/ipn/ipnlocal.(*ExtensionHost).DetermineBackgroundProfile` | Windows background profile; inactive on Linux |
| 11 | `tailscale.com/ipn/ipnlocal.(*LocalBackend).CheckIPNConnectionAllowed` | Windows current-user gate; no Linux current-user ID |
| 12 | `...CheckIPNConnectionAllowed.deferwrap1` | Deferred unlock; Windows path |
| 13 | `tailscale.com/ipn/ipnlocal.(*LocalBackend).SetCurrentUser` | Windows current-user/profile transition |
| 14 | `...SetCurrentUser.deferwrap1` | Deferred unlock; Windows path |
| 15 | `tailscale.com/ipn/ipnlocal.(*LocalBackend).resolveBestProfileLocked` | Generic resolver; Linux retains current profile |
| 16 | `tailscale.com/ipn/ipnlocal.(*LocalBackend).switchToBestProfileLocked` | Generic profile switch; Windows multi-user caller path |
| 17 | `tailscale.com/ipn/ipnlocal.(*LocalBackend).tryLookupUserName` | Windows user-conflict diagnostics |
| 18 | `tailscale.com/ipn/ipnlocal.(*profileManager).DefaultUserProfile` | Per-user profile selection; Windows model |
| 19 | `tailscale.com/ipn/ipnserver.(*Server).addActiveHTTPRequest` | Request tracking; not the Linux UID gate |
| 20 | `...addActiveHTTPRequest.deferwrap1` | Deferred cleanup wrapper |
| 21 | `...addActiveHTTPRequest.func1.deferwrap1` | Deferred request cleanup wrapper |
| 22 | `tailscale.com/ipn/ipnserver.(*Server).blockWhileIdentityInUse` | Waits for Windows user-conflict release |
| 23 | `...blockWhileIdentityInUse.func1` | Conflict-state closure |
| 24 | `...blockWhileIdentityInUse.func1.deferwrap1` | Deferred unlock wrapper |
| 25 | `tailscale.com/ipn/ipnserver.(*Server).checkConnIdentityLocked` | Conflict check; Windows-style user IDs are empty on Linux |
| 26 | `tailscale.com/ipn/ipnserver.(*inUseOtherUserError).Error` | Error wrapper; Windows conflict path |
| 27 | `tailscale.com/ipn/ipnserver.(*inUseOtherUserError).Unwrap` | Error wrapper; Windows conflict path |
| 28 | `tailscale.com/ipn/ipnserver.connIsLocalAdmin` | Root-only local-admin check; active |
| 29 | `tailscale.com/ipn/ipnserver.inUseOtherUserError.Error` | Error method wrapper; Windows conflict path |
| 30 | `tailscale.com/ipn/ipnserver.inUseOtherUserError.Unwrap` | Error method wrapper; Windows conflict path |
| 31 | `tailscale.com/ipn/localapi.InUseOtherUserIPNStream` | Windows watch-IPN conflict notification |

REA recorded 31/31 extraction passes. Several wrapper/init symbols have zero machine instructions in the REA inventory; this is recorded as symbol extraction, not as a claim that each has a standalone instruction body. REA also reported indirect/unresolved call references in some functions; source review is used to resolve their semantics.

## Build-tag consequence

The peercred profile must not use `ts_omit_unixsocketidentity`.

With Unix socket identity omitted:
- `ConnIdentity.IsReadonlyConn` does not enforce peer UID read-only behavior on platforms that no longer use peer credentials.
- `connIsLocalAdmin` explicitly returns true for all clients when `HasUnixSocketIdentity` is false.
- `addActiveHTTPRequest` takes its no-op path on non-Windows systems.

Socket filesystem permissions still limit who can open the socket, but they do **not** recreate per-UID LocalAPI authorization once a client has connected. The single-user profile is therefore a separate compatibility mode, not a security-equivalent substitute for peercred.

## Physical verification and open gaps

- true vale peercred test node joined with `tag:co-admin`, `tag:exit`, and `tag:ssh`.
- Operator durability was verified after logout and restart against the same state, using both `--operator=nobody` and `PORTABLE_TS_OPERATOR=nobody`.
- UID 65534 operator write succeeded; unrelated UID 65533 with the same supplementary socket group was denied; operator filesystem Serve was denied.
- Outbound Tailscale SSH from the true-vale test node to Altare succeeded.
- Altare single-user test node advertised/selected the true-vale exit node. SOCKS5 (including client-side DNS resolution) and HTTP proxy with literal IP successfully exited through true vale. Proxy-side hostname resolution failed in the first Altare test.
- Altare startup reported `inotify_init1: too many open files` despite a very high process FD limit and low visible FD count. Tracked in GitHub issue #45.
- Inbound Tailscale SSH to the unprivileged peercred node failed when targeting root with `can't switch user`; a same-UID target was blocked earlier by tailnet SSH policy, so that path remains unproven. Tracked in GitHub issue #46.
- Botkeep's Sigillo access is now authenticated and the test-key secret is present. Its existing Tailscale daemon's LocalAPI socket currently refuses connections; no production process or state was modified. A separate botkeep physical runtime test remains pending.

No production Tailscale service, host DNS configuration, ACL, or persistent node state was changed by these tests.

## Addendum: physical rootless and DNS validation (2026-12-14)

### True-vale peercred runtime, launched through Sigillo

The existing isolated test node `pt-e2e-tv-20261214` was restarted with its existing state through Sigillo, then dropped to the `portable-ts` account. The wrapper and embedded `tailscaled` both ran as kernel UID 999/GID 988.

- The embedded daemon SHA-256 remained identical to the official peercred binary above.
- `TS_AUTHKEY`, `TS_TEST_TOKEN`, and `GITHUB_API_TOKEN` were absent from both wrapper and daemon environments. The temporary bootstrap auth-key file was absent after startup. `PORTABLE_TS_OPERATOR=nobody` was retained by the wrapper configuration and not passed to `tailscaled`.
- `tailscale get operator` returned `nobody` after restart.
- UID 65534 (`nobody`) with supplementary GID 988 successfully changed `accept-dns`; UID 65533 with the same supplementary GID was rejected with `checkprefs access denied`.
- The operator was rejected when attempting filesystem Serve: `401 Unauthorized: must be root to serve a path or Unix socket`. Serve remained unconfigured, and `accept-dns=true` was restored.
- Outbound Tailscale SSH from this UID-999 node to `root@pt-e2e-altare-20261214` succeeded.
- Inbound SSH from Altare to `root@pt-e2e-tv-20261214` returned `can't switch user`, as expected for a daemon that cannot elevate to UID 0. A same-UID target remains unverified because current tailnet SSH policy rejects that username before local identity-switch handling.

### Altare single-user PRoot profile

The isolated Altare daemon uses the official single-user binary hash `59631b85b0d1481dbe9eb5eba011209c28eebfb5faa00444a61f0a3204a67718`. It runs as PRoot's simulated root, but the kernel reports UID 988; this is not host UID 0. Its LocalAPI socket is mode 0600 and `tailscale get operator` is empty, confirming peercred-only operator configuration is not active in this profile. Inbound SSH to `root@` works within the PRoot environment; this must not be described as unrestricted host-root access.

### Exit-node DNS root cause and test-only workaround

The previous Altare proxy-DNS failure was traced to the true-vale exit node's PeerAPI DNS proxy:

- The true-vale test node's netmap DNS config has no global `DNS.Resolvers` or `FallbackResolvers`; it only has tailnet split-DNS routes.
- The true-vale host `/etc/resolv.conf` points to Tailscale's own `100.100.100.100` service IP.
- Upstream Tailscale 1.106.5 `HandlePeerDNSQuery` avoids forwarding back to `100.100.100.100` to prevent recursion and then relies on the node's configured default resolvers. With no default resolver configured, the PeerAPI DNS endpoint returned `RCodeServerFailure` for public names.
- The isolated true-vale exit-node process was restarted inside a private mount namespace with `/etc/resolv.conf` set to `1.1.1.1` and `1.0.0.1`. The host's real resolver file was not changed. The PeerAPI DNS endpoint then returned public A records.
- With that test-only upstream, Altare's SOCKS5 remote-DNS and HTTP-proxy hostname requests passed for `api.ipify.org`, `example.com`, and `www.cloudflare.com` (all HTTP 200); egress was true vale (`67.213.121.191`). This also passed with the true-vale daemon running as UID 999/GID 988.

The initial investigation established that a persistent fix needs a reachable upstream for public PeerAPI DNS. On 2026-12-15, Amin approved an opt-in per-runtime resolver list instead of changing tailnet-wide DNS or the host resolver. Implementation and isolated physical verification are recorded below; issue #48 remains open until PR CI/review is complete.

### Altare inotify quota remains separate

- PRoot reports UID 0, but `/proc/self/status` reports kernel UID 988. Attempts to switch to other real UIDs fail with `Operation not permitted`.
- `fs.inotify.max_user_instances=128`; the container view showed 35 processes and one visible inotify FD. Direct `inotify_init1` probes intermittently returned `EMFILE` (errno 24), while other periods allowed sequential probes to succeed.
- Hidden host processes sharing kernel UID 988 may consume instances outside the container's visible PID namespace, but this remains a hypothesis, not a proven attribution.
- Altare proxy DNS passed while `inotify_init1` still returned `EMFILE` once the exit node had a working upstream resolver. The inotify condition is therefore not the cause of issue #48. No host sysctls or file limits were changed. Tracked in issue #45.

### Idle resource sample

One 15-second idle sample at diagnostic verbosity `--verbose=2`, covering wrapper plus `tailscaled` only:

| Profile | Kernel UID:GID | Combined PSS | CPU tick delta | I/O delta |
|---|---:|---:|---:|---:|
| true vale peercred | 999:988 | 105,256 KiB | 2 | 1,815 bytes |
| Altare PRoot single-user | 988:988 | 108,234 KiB | 2 | 4,087 bytes |

These are one-off measurements, not a benchmark. Repeat at production verbosity 0 before setting a stable Ghost Profile resource budget.

### Remaining physical blocker and release state

- Botkeep's RDC device is still offline (last seen more than one hour ago); Tailscale ping to `100.121.133.53` timed out. No process, state, or ACL changes were made there. Physical Botkeep validation remains pending.
- CI for commit `fc561ccc47dd7ab7bdd6384bb5c5feb07171e3df` passed all 8 workflow stages (tests, vet, AMD64/ARM64 builds, CLI smoke, and artifacts). PR #42 remains Draft; no merge or release was performed.
- The REA inventory remains 31/31 extraction passes. The Go 1.27.4 Ghidra pseudocode caveat above still applies; semantic conclusions rely on assembly/call-graph evidence plus the matching upstream source, not pseudocode alone.

No production Tailscale service, host resolver file, ACL, sysctl, route, or persistent production state was changed by these tests.


## Additional verification — 2026-12-15

### Inbound TailSSH under an unprivileged peercred daemon

- Upstream Tailscale 1.106.5 `ssh/tailssh/process_unix.go` explicitly documents that a non-root `tailscaled` can run sessions only as its own effective UID. `canSwitchToLocalUser` rejects a different UID before session startup.
- The session incubator skips `Setgid` and `Setuid` when the requested IDs already match the daemon, and tolerates an unprivileged `setgroups` failure only when the requested supplementary groups already match the current groups.
- Compiled the unmodified upstream `tailscale.com/ssh/tailssh` test binary and ran `TestSessionPTYMasterNotInheritedByLaterSessions` as UID 999/GID 988. PASS (0.19s). This exercised SSH session startup, a PTY session, a second session, and child-FD isolation with the daemon and local user both mapped to `portable-ts` UID 999.
- Physical Tailnet inbound SSH to `root@` still fails with `can't switch user`, as expected. The same-UID Tailnet attempt is rejected earlier by the current SSH policy, so physical same-UID acceptance remains unverified without a policy change. No ACL was changed. Tracked in issue #46.
- Supported peercred SSH contract: same-UID sessions only; no privilege elevation or cross-user switching.

### PeerAPI DNS resolver A/B/A confirmation

- Verified that the isolated true-vale exit-node daemon uses a distinct mount namespace and a private tmpfs mount for `/etc/resolv.conf`; its resolver file has a different device/inode from the host file.
- With the private resolver set to `1.1.1.1` and `1.0.0.1`, the PeerAPI `/dns-query` endpoint returned public A records. Changing only that private resolver to `100.100.100.100` produced `DNS RCode = RCodeServerFailure`; restoring the public upstream immediately restored successful A-record responses. The host resolver was not changed.
- This is a direct A/B/A reproduction of the Tailscale 1.106.5 PeerAPI DNS behavior. The test node's netmap has no global/default resolvers, so when the host resolver points back to the Tailscale service IP the PeerAPI avoids recursion and has no upstream for public names.
- The Altare proxy matrix passed again with the true-vale Exit Node selected: SOCKS5 remote DNS and HTTP proxy hostname requests for `api.ipify.org`, `example.com`, and `www.cloudflare.com` all returned HTTP 200; egress remained `67.213.121.191`. Altare's raw `inotify_init1` probes still returned `EMFILE`, confirming the DNS and inotify findings are independent.
- Issue #48 remains open pending an approved persistent upstream-resolver configuration. No tailnet-wide DNS, host resolver, ACL, route, or production service was changed.

### Issue closure status

- #43 closed after full parent-death E2E on true vale (both profiles) and Altare PRoot, including same-state identity recovery.
- #44 closed after physical operator-durability E2E and passing CI.
- #47 closed after physical Sigillo environment-scrubbing E2E and passing validation.
- #45 remains open: three further raw `inotify_init1` probes on Altare returned `EMFILE`; only one inotify FD was visible across the 36-process PID namespace, so the exact host-level quota consumer remains unknown.
- #46 closed after investigation: upstream same-UID TailSSH works as UID 999, but the current Tailnet SSH policy maps only root and runner, so it rejects portable-ts before the daemon. A physical same-UID Tailnet retest is deferred until an explicitly approved narrow policy rule is added.
- #48 remains open pending PR CI/review for the approved opt-in per-runtime PeerAPI DNS resolver fallback.

### Follow-up PRoot and Ghost Profile measurement — 2026-12-15

- A transient `unshare -Ur` probe inside Altare PRoot failed with `Operation not permitted`. The process reports kernel UID/GID 988:988, `CapEff=0`, `NoNewPrivs=1`, and `Seccomp=2`; `/proc/sys/user/max_user_namespaces` is nonzero (1,028,420). This points to the container security boundary, not a zero user-namespace quota. No namespace or host security setting was changed.
- Restarted only the isolated Altare runtime with the same state and node identity at `--verbose=0`. It rejoined online with the same IP and retained the true-vale Exit Node selection.
- A 10-second idle sample of wrapper plus daemon measured 96,616 KiB combined PSS (~94.35 MiB), 15 threads, 27 FDs, zero CPU tick delta, and zero `/proc/<pid>/io` read/write byte delta. The sample excludes the parent Sigillo process and the rest of the container; it is not a statistical benchmark.
- After restart, SOCKS5 remote DNS and HTTP proxy hostname requests for three public domains all returned HTTP 200 through true vale, with egress `67.213.121.191`. Three raw inotify probes still returned `EMFILE` (errno 24), confirming that the inotify issue persists independently.


### Optional PeerAPI resolver fallback implementation — 2026-12-15

- Added `portable-ts run --peerapi-dns-resolvers=1.1.1.1,1.0.0.1`. The list accepts up to four comma-separated IPv4/IPv6 address literals, uses DNS port 53, and is disabled by default. Hostnames, ports, unspecified/multicast addresses, duplicates, scoped IPv6, and Tailscale's own service IPs are rejected.
- The build applies a fail-closed source patch to pinned upstream Tailscale 1.106.5 `net/dns/resolver/tsdns.go`. The PeerAPI handler uses the explicit list only when the system stub resolver points back to Tailscale and no configured global or matching split-DNS route exists. `HasConfiguredRouteFor` preserves configured global routes and split-DNS routes, including resolver-less routes. When `/etc/resolv.conf` points to another resolver, upstream behavior is unchanged.
- The wrapper passes the validated list only to its embedded `tailscaled` child as `TS_PEERAPI_DNS_RESOLVERS`; it does not inherit ambient values from the host environment. No resolver file is written or mounted by the runtime.
- Physical E2E on 2026-12-15: restarted only the isolated true-vale peercred test runtime with its private mount namespace resolver deliberately set to `100.100.100.100` and the new explicit fallback enabled. Its mount namespace remained distinct from the host. The Altare test runtime continued selecting this true-vale node as Exit Node.
- Altare SOCKS5 remote-DNS and HTTP-proxy hostname requests for `api.ipify.org`, `example.com`, and `www.cloudflare.com` all returned HTTP 200. Both proxy paths egressed through true vale (`67.213.121.191`), while direct Altare egress remained `88.211.218.115`. This demonstrates that hostname resolution and traffic both used the isolated true-vale Exit Node path while its system resolver pointed to Tailscale's own service IP.
- A MagicDNS/PeerAPI hostname request also reached the true-vale PeerAPI endpoint (expected HTTP 403 `invalid peerapi request` for a generic GET), confirming that the existing tailnet-name path remained reachable. The code-level route guard preserves configured split-DNS routes.
- Local validation: wrapper tests, `go vet`, and both profile-tag test/vet commands passed; the full upstream `tailscale.com/net/dns/resolver` package tests passed. Four Linux artifacts (AMD64/ARM64, single-user/peercred) built and passed SHA256 verification; AMD64 `version`/`doctor` smoke tests passed. ARM64 artifacts were cross-built and ELF architecture-checked, not executed on the AMD64 host.
- The invalid self-resolver `100.100.100.100` was rejected before daemon startup. The explicit resolver environment variable was confirmed present in the test daemon. The host resolver, tailnet-wide DNS, ACLs, host routes, production services, and production state were not changed.
- Issue #48 remains open pending PR CI and review; no release or merge has been performed.

### Altare PRoot MagicDNS: proxy path vs OS resolver — 2026-12-15

- Official embedded Tailscale CLI on the isolated Altare single-user runtime reports the true-vale peer as `pt-e2e-tv-20261214.tail57d500.ts.net.` (`100.127.8.123`). `tailscale ping 100.127.8.123` passes 3/3 via DERP(ams), while `tailscale ping pt-e2e-tv-20261214.tail57d500.ts.net` fails before peer selection with `lookup ... on 127.0.0.11:53: no such host`.
- Altare `/etc/resolv.conf` remains Docker's `127.0.0.11` stub with external upstreams `1.1.1.1` and `1.0.0.1`. `ip route get 100.100.100.100` routes via the container default gateway `172.18.0.1`; there is no TUN route for the Tailscale service IP in this userspace-networking setup. The stub returns the public `ts.net` SOA rather than the tailnet peer A record.
- Crucially, the same MagicDNS FQDN resolves successfully inside the portable-ts SOCKS5 remote-DNS and HTTP-proxy dial paths: requests to the true-vale PeerAPI endpoint return the expected HTTP 403 for a generic GET, proving that the proxy paths resolved and reached the peer. Public SOCKS5 hostname control (`api.ipify.org`) returns HTTP 200.
- Control: true vale's host `/etc/resolv.conf` points to `100.100.100.100`; a direct query returns the Altare peer A record and the official CLI resolves/pings Altare by MagicDNS name.
- Conclusion: this is a narrower OS resolver integration limitation in Altare's Docker/PRoot userspace-networking environment, not a general MagicDNS failure in the Tailscale proxy dial path. The opt-in PeerAPI public DNS fallback from #48 does not configure the host resolver and does not make MagicDNS available to arbitrary host applications. Tracked in issue #49. No resolver file, host route, tailnet DNS, or production state was changed.

### Altare inotify quota follow-up — 2026-12-15

- Pinned upstream Tailscale 1.106.5 `feature/linuxdnsfight.watchFile` uses inotify only to watch the directory containing `resolv.conf` for external edits. `directManager.runFileWatcher` treats setup failure as best-effort: it logs `dns: inotify: ...` and returns. This watcher is not part of DNS forwarding and does not select a different DNS resolver.
- At the latest sample, 35 processes with kernel real UID 988 were visible in the Altare PID namespace and one inotify instance was visible. After earlier `EMFILE` failures, one raw `inotify_init1` succeeded and 40 sequential create/close probes passed. The failure is intermittent; this does not identify a host-level quota consumer outside the container view.
- SOCKS5 remote-DNS and HTTP-proxy hostname E2E passed while separate raw inotify probes had previously returned `EMFILE`, confirming that the proxy DNS failure is independent. See #45 and #49.
- No sysctl, UID, host file limit, resolver file, ACL, or production service was changed.

### Tailscale Serve isolated functional check — 2026-12-15

- On the isolated true-vale peercred runtime, started a temporary loopback HTTP upstream at `127.0.0.1:18743` and configured the embedded official CLI with `tailscale serve --bg --http=8080 http://127.0.0.1:18743`.
- `tailscale serve status` reported the expected tailnet-only HTTP endpoint and loopback upstream. A request to the Serve FQDN through the same node's SOCKS5 proxy returned HTTP 200 with the expected test body.
- From Altare, the same endpoint through SOCKS5 failed with SOCKS code 1 and HTTP proxy timed out. The existing tailnet policy blocks the reverse true-vale-to-Altare TCP/443 path; this Serve-port cross-node check is therefore policy-limited/inconclusive. No ACL/policy changes were attempted.
- Cleanup completed: `tailscale serve reset`, temporary HTTP server stopped, and temp directory removed; `serve status` returned `No serve config` afterward.
- Funnel was not enabled because it would expose the test service publicly; no public exposure was authorized or performed.


### Altare MagicDNS follow-up: CLI peer-map lookup and local DNS listener feasibility — 2026-12-15

- On the isolated Altare PRoot node (`pt-e2e-altare-20261214`, Tailscale 1.106.5), `tailscale status --json` lists the online true-vale peer as `pt-e2e-tv-20261214.tail57d500.ts.net.` (`100.127.8.123`).
- `tailscale ping pt-e2e-tv-20261214` succeeds via DERP(ams), as does `tailscale ping pt-e2e-tv-20261214.tail57d500.ts.net.`. The CLI resolves these from its LocalAPI peer list; exact-FQDN matching requires the trailing dot. Without the trailing dot, the CLI falls through to the ordinary OS resolver.
- `getent ahostsv4` for the FQDN still fails. `/etc/resolv.conf` remains Docker's `127.0.0.11`; `100.100.100.100` routes via `172.18.0.1`, not through the userspace Tailscale engine, and an explicit query to quad-100 did not return the peer record.
- Temporary UDP and TCP bind-only probes to both `127.0.0.1:53` and `127.0.0.11:53` pass under the Altare PRoot process credentials. Public DNS through Docker's configured `127.0.0.11` resolver still works (`getent example.com` and `dig @127.0.0.11 example.com` pass). Bind availability does not prove that a listener can safely take over that path: no listener was started because Altare shares this container network namespace with production processes, and intercepting DNS could disrupt them. A loopback listener alone therefore does not establish transparent resolver integration.
- No resolver file, Docker/host DNS, route, ACL, or production state was changed. No DNS bridge was implemented: the daemon's internal resolver access path and a safe way to direct ordinary applications to a local listener remain unproven.

### REA binary-level audit: PeerAPI DNS control flow — 2026-12-15

Artifact identity and scope:

- REA 6.9.0 inspected the extracted reference daemon at `/tmp/rea-v026-extract-peercred/bin/1.106.5/amd64/tailscaled`, SHA-256 `8ca89f0b1ddaf6c308d6c18f424ac5774a34aa3582c6b7fe4e65743f3d0f2689`. Its embedded Go build record identifies `go1.27.4`, module `tailscale.com/cmd/tailscaled`, Tailscale `v1.106.5`, and the `github.com/tailscale/peercred` dependency. The build record is artifact metadata, not proof of compiler or dependency authenticity.
- Static strings in that reference artifact include `HandlePeerDNSQuery`, `stubResolverForOS`, `forwardWithDestChan`, `HasConfiguredRouteFor`, and `userDialResolveAll`. The custom `portablePeerAPIDNSResolversFromEnv` symbol is not part of that reference artifact; it exists only in the patched test daemon.
- Function-level REA/Ghidra evidence was collected from the isolated, patched physical test daemon `/tmp/portable-ts-physical-tv/state/bin/1.106.5/amd64/tailscaled`, SHA-256 `14aac7ee0aca27644d8276c6c18b87c1e0303441023ed254dda5e93d64f077d9`, which reports the same Tailscale `v1.106.5` and Go `1.27.4` build identity. This is the same-version implementation under test, not the unmodified reference artifact.

Observed function entries in the patched test daemon:

- `tailscale.com/net/dns/resolver.(*Resolver).HandlePeerDNSQuery` — `0x979f60`.
- `tailscale.com/net/dns/resolver.portablePeerAPIDNSResolversFromEnv` — `0x979860` (portable-ts patch only).
- `tailscale.com/net/tsdial.(*Dialer).userDialResolveAll` — `0x95f620`; its closure at `0x961320` calls `PeerAPIHTTPClient`.
- `tailscale.com/ipn/ipnlocal.(*peerAPIHandler).handleDNSQuery` — `0xced020`.

REA decompilation and native value-flow extraction were available and not truncated for these selected functions. The recovered pseudocode agrees with the pinned source control flow:

1. The PeerAPI DoH handler checks DNS availability and peer/name authorization, parses the request, creates a five-second request context, and calls `Resolver.HandlePeerDNSQuery`. The response can additionally be observed by the App Connector path; that is separate from resolver selection.
2. `HandlePeerDNSQuery` parses the DNS question and applies `allowName` before forwarding. On Linux it reads the system stub resolver. If that resolver is an ordinary address, it forwards to that address exactly as upstream does.
3. If the stub resolver is Tailscale's own service IP (IPv4 or IPv6), or no system nameserver is available, the portable-ts patch first asks `HasConfiguredRouteFor` about the queried FQDN. A configured global route or matching split-DNS route suppresses the portable fallback. This includes an intentionally resolver-less configured route: the route-presence test is independent of whether the route has resolver entries. Ambient cloud-host fallback resolvers are excluded by upstream `HasConfiguredRouteFor`.
4. Only when no configured route matches does the handler read `TS_PEERAPI_DNS_RESOLVERS`. The helper accepts at most four literal IP addresses, rejects parse failures, unspecified and multicast addresses, scoped addresses, Tailscale's own service IPs, and duplicates, and fixes the destination port to 53. `forwardWithDestChan` receives this explicit resolver list; an empty list retains upstream resolver selection.
5. The wrapper supplies the validated environment value only to its embedded daemon child. The option is absent by default, does not inherit an ambient host value, and does not edit the host resolver, tailnet DNS settings, or routes.

This confirms the intended separation: PeerAPI DoH DNS for peers using an Exit Node/App Connector is not the same mechanism as ordinary host `getaddrinfo`/libc resolution. `userDialResolveAll` is a distinct dial-time resolution path; its presence in the binary is not evidence that the container's OS resolver has been integrated with MagicDNS. The Altare PRoot OS-resolver limitation in #49 therefore remains separate and is not claimed fixed by #48.

Analysis limitations:

- Ghidra 12.2 reports Go 1.27.4 as untested and cannot recover the Go bootstrap/RTTI types. In the selected dossiers, Ghidra's function-body AddressSet was only one byte at the entry even though decompiler pseudocode was returned. Consequently, empty caller/callee/reference lists are not evidence of no callers, and this audit does not claim a complete machine-code call graph or semantic equivalence to source.
- The unmodified reference artifact was identified by REA's Go build metadata and static strings. A full Ghidra decompilation of that separate SHA-256 was not completed; function-level decompilation cited above is from the same-version patched physical test daemon. Upstream source mapping and physical A/B/A/E2E results provide the independent cross-check.
- High-p-code is a decompiler reconstruction, not original source or runtime behavior. The value-flow extractor's no-truncation result means only that its own selected-function limits were not reached; it does not remove the cross-function, aliasing, or unresolved-indirect-flow limitations.

Conclusion: the persistent fix for #48 is the opt-in per-runtime resolver fallback already implemented in PR #42 (`19a038ee2062ee452b9dd20130e578ae1914167c`), not a global DNS or host-resolver change. Its trigger is narrow, its precedence guard preserves configured tailnet DNS routes, and the isolated physical A/B/A plus cross-node SOCKS5/HTTP proxy tests demonstrate the failure-to-success transition. No additional code change was justified by this REA pass. Issue #48 was subsequently closed as implemented and physically validated in draft PR #42; closure records implementation, not merge or release. Do not roll out a production DNS configuration as part of this audit.

### Embedded executable integrity and atomic extraction — 2026-12-15

Issue #29 reproduced a real same-size tampering case: the v0.2.0 extractor trusted the expected `.sha256` sidecar plus file size/mode and never hashed the current executable. The repair in this branch now:

- Computes the expected digest from the embedded payload and verifies the actual on-disk bytes before skipping extraction.
- Uses `Lstat` and file-identity checks to reject symlinks/non-regular files and to ensure the path still names the file that was hashed.
- Serializes concurrent installers for the same versioned path with an advisory file lock. The lock is kernel-released if a process exits unexpectedly.
- Writes each executable and sidecar to a unique temporary file in the same directory, applies the intended mode, writes and `fsync`s the file, atomically renames it, and syncs the containing directory. A failed write leaves the previous destination intact; the sidecar is replaced atomically only after the executable.
- Adds regression coverage for same-size byte tampering with an unchanged valid sidecar, wrong sidecar, truncated and oversized files, missing executable bits, symlink destinations (even with a matching sidecar), interrupted writes, and 12 concurrent extraction attempts.

A build-tagged test (`portable_embed`) additionally loads the real embedded `tailscaled` and `tailscale` payloads and exercises install → same-size tamper → verify rejection → repair for both artifact names under both `amd64` and `arm64` versioned paths. This validates bytes and extraction behavior for cross-built ARM64 payloads on the AMD64 host; it does not execute ARM64 code.

### SFTP dependency security override — 2026-12-15

- Official Tailscale v1.106.5 declares `github.com/pkg/sftp v1.13.11`, but that version is affected by GO-2026-7077 / GHSA-2cq8-f6vp-3rjq. The Go vulnerability database marks versions before v1.13.13 affected and v1.13.13 fixed. The portable root module therefore intentionally overrides the upstream pin to `v1.13.13`; this is a deliberate security divergence, not accidental dependency drift. See https://pkg.go.dev/vuln/GO-2026-7077 and https://github.com/pkg/sftp/releases/tag/v1.13.13.
- The root module graph selects `github.com/pkg/sftp v1.13.13` for the embedded daemon; the upstream module's v1.13.11 edge remains visible in the graph but loses to the root module's higher selected version. `github.com/kr/fs v0.1.0` is included as the new indirect dependency required by v1.13.13.
- `go test github.com/pkg/sftp` passes. The advisory-specific `TestRequestServerPipelinedOpenRead` passes under the Go race detector and is now part of both existing build and release workflow test steps. The upstream `TestIntegrationSFTP` was rerun against a daemon built from the current v1.106.5 source and the selected v1.13.13 graph: both SFTP v2 and forced-v1 transfer subtests passed, including create/write/read-back and ownership checks. Temporary test user/groups and test files were removed after the run.
- AMD64 and ARM64 daemon build metadata both report `github.com/pkg/sftp v1.13.13`. The four portable artifacts (AMD64/ARM64 × peercred/single-user) built successfully; SHA256SUMS verification passed. AMD64 CLI smoke tests passed. ARM64 remains cross-built/metadata-checked, not executed on this host.

The published v0.2.0 artifact remains immutable. These changes are unreleased and live only on the PR branch.


### Altare inotify quota final confirmation — 2026-12-15

- Added `scripts/probe-inotify-prroot.sh`, a read-only bounded diagnostic (20 serial init/close probes and at most two simultaneous instances) that records kernel UID, UID map, `RLIMIT_NOFILE`, inotify sysctls, visible holders, DNS status, and optional direct/proxy DNS checks. It was run on both Altare and True Vale.
- Altare PRoot reports `id` UID 0 (and `runuser -u nobody` reports 65534), but `/proc/PID/status` shows kernel UID 988 for both. With `max_user_instances=128`, Altare probes varied from one available concurrent slot to none; the final script run had 20/20 serial failures and 0/2 simultaneous opens, all `EMFILE`. Only PID 108 (`tail -f /dev/null`) held a visible inotify FD; the daemon itself had none. Other quota consumers cannot be enumerated from the PRoot PID namespace.
- True Vale's isolated process with kernel UID 999 and the same max of 128 opened two simultaneous instances via the script (and 16 in a separate bounded probe); its OS resolver resolved Altare MagicDNS. This is a cross-host comparison, not a same-host controlled experiment.
- Source audit remains decisive for semantics: `feature/linuxdnsfight.watchFile` watches the directory containing `resolv.conf` for external edits; `directManager.runFileWatcher` treats setup failure as best-effort and returns after logging. It does not select a different DNS manager, change resolver selection, or disable forwarding.
- On Altare, direct public DNS through Docker and SOCKS5/HTTP proxy remote-DNS both returned HTTP 200; OS MagicDNS lookup still fails due the separate Docker/PRoot resolver integration limitation tracked in #49. The inotify failure does not cause the proxy DNS failure from #48 or the OS MagicDNS issue #49.
- No host sysctl, UID, resolver file, ACL, production service, or published artifact was changed. #45 is resolved as a reproduced and documented host UID quota constraint; exact external quota holders remain unobservable from this environment.

### LocalAPI DNS query path and Altare MagicDNS — 2026-12-15

- Pinned Tailscale 1.106.5 registers LocalAPI `dns-query` when DNS build features are enabled. `serveDNSQuery` requires write permission, calls `LocalBackend.QueryDNS`, and returns a JSON object containing the DNS wire response plus the upstream resolver list. Upstream source labels this endpoint as for debugging/testing; it is not being treated as a supported production DNS transport.
- The Altare LocalAPI query returned the True Vale MagicDNS A record `100.127.8.123` and public A/AAAA answers for `example.com`. The selected resolver was the True Vale PeerAPI DoH endpoint `http://100.127.8.123:54467/dns-query`.
- The same endpoint worked on True Vale when called as the configured LocalAPI operator `nobody`, with a temporary isolated socket-parent ACL; a final cleanup audit explicitly removed the named entry and restored the parent directory to its original `0750` mode.
- A throwaway UDP bridge on a dedicated `127.0.0.1:5353` listener successfully translated DNS queries to LocalAPI and returned MagicDNS/public answers. It was stopped and removed. This demonstrates an opt-in custom-DNS-port path, but does not change ordinary OS resolver behavior.
- Ordinary Altare OS MagicDNS remains blocked by the userspace-networking/Docker resolver integration (#49): no TUN route exists for `100.100.100.100`, `/etc/resolv.conf` remains Docker's `127.0.0.11`, and standard applications do not query the dedicated port. No shared port-53 listener, resolver-file change, Docker DNS change, ACL, route, or sysctl was applied. Issue #49 was closed as `not_planned` on 2026-12-15; this remains a documented platform limitation, not an implemented feature.
