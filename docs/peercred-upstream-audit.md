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
