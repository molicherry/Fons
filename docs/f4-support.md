# Minimum systems and service combinations

English | [简体中文](f4-support.zh-CN.md)

The rebuild commands below target the retained review inputs at `40d5627`. Follow the [F4.3 procedure](f4-3.md) for separate checkouts of the current branch and the retained packages.

The 2026-12-29 [qualification index](evidence/f4/amd64-review-20261229/index.json) qualifies exact combinations for the [private release](f4-release.md) and [Go source review](f4-freeze.md). Use the [machine rules](../tests/qualification/support.json) and the [offline check](f4-production.md) before reusing a result. Nine positive profiles cover three client builds, two private package environments, two container smoke tests and two workspace environments. Do not mix their components.

## Native observations

| Profile | System actually tested | Scope |
| --- | --- | --- |
| [Debian](evidence/f4/amd64-review-20261229/debian.json) | Debian 13 amd64, Linux 6.18.64, glibc 2.41, overlay | Go module clients and exact CLI and notebook bytes from the Linux ZIP |
| [Windows](evidence/f4/amd64-review-20261229/windows.json) | Windows Server 2022 amd64, build 10.0.20348, fixed local NTFS | Go module clients and exact CLI and notebook bytes from the Windows ZIP |
| [Ubuntu](evidence/f4/amd64-review-20261229/ubuntu.json) | Ubuntu 24.04 amd64, Linux 7.0.0-1020-azure, glibc 2.39, ext4 | Source-built clients. Default program size and dependency list match Debian. Executable hashes differ. |

The lowest kernel observed here for native Linux is 6.18.64. The minimum measured Windows release is Server 2022 build 20348. Earlier kernels, Windows desktop, newer server editions, alternative file systems and other CPU targets remain unqualified. There is no automatic range covering later builds. AMD64 uses `GOAMD64=v1`. It does not prove every x86-64 processor or memory size. Both ARM64 targets remain deferred.

[Run 52442317256](https://github.com/molicherry/Fons/actions/runs/52442317256) used a native Windows job and a separate Ubuntu job. Neither job uploaded a binary. Go 1.26.0, `CGO_ENABLED=1`, `GOMAXPROCS=4`, the module checksum and independent application locks were identical. The default CLI stayed at 8,122,633 bytes and 151 packages on Linux and 7,785,472 bytes and 168 packages on Windows. On Debian and Windows the reviewed program digests match F3. The default excludes Web, Wasm, extra drivers and the release checker. Build or review dependencies are unnecessary to run the CLI.

The separate [application kits](f4-apps.md) passed on these three native systems. The tools and generated amd64 applications use `CGO_ENABLED=0` and `GOAMD64=v1`. Building the default reference executable still uses the original settings. A deployment needs a local private volume and room for every retained copy. See the [installer limits](f4-install.md). The developer compiler and optional editor build dependencies stay off the deployment host.

### Reproducing Linux builds

The [supplemental index](evidence/f4/amd64-builds-20261229/index.json) binds the [Debian reconstruction](evidence/f4/amd64-builds-20261229/debian.json) and [Ubuntu run](https://github.com/molicherry/Fons/actions/runs/52445726371) to their respective native program hashes. Its SHA-256 is `bb98902e33e6f2353c7a1d0625d3ad8ed95d42cf16d501a93a8998cd16ba96aa`. Each builder reproduced its own default CLI and private notebook. The four Go tools and both dependency graphs matched across builders. Excluding the compiler intrinsic `unsafe`, the archives outside the cgo dependency chain matched for all 138 CLI packages and all 140 notebook packages.

Only `net` and `runtime/cgo` used cgo directly. Their archives differed, as did the aggregate of their dependents. Both programs became byte-identical across builders with only `CGO_ENABLED=0` changed. This isolates the difference to the cgo build path. GCC versions differed (14.2.0 and 13.3.0) along with other host inputs. The comparison cannot attribute the cause to GCC alone. Keep the original `CGO_ENABLED=1` programs and pin the builder for each release. The controls have no deployment approval.

The first check below verifies the saved comparison offline. The second reproduces it on the measured Debian builder using the [source review prerequisites](f4-freeze.md) with dependencies cached. It checks the original program hashes and compares the control builds with the [Ubuntu records](evidence/f4/amd64-builds-20261229/ubuntu.json). A new run records its own tooling revision.

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
npm run test:f4:review
python3 -B tests/qualification/builds.py \
  --against docs/evidence/f4/amd64-builds-20261229/ubuntu.json --out "$trial/debian.json"
```

## Linux dynamic loader

The original Linux ZIP contains two ELF64 x86-64 programs. Both require `/lib64/ld-linux-x86-64.so.2`, `libc.so.6` and symbols through `GLIBC_2.34`. This is a loader requirement for the given binaries. A host meeting it still needs kernel, storage and workload checks. The CLI uses cgo via the Go runtime and networking. The Go module `modernc.org/libc` has a separate version.

| Pinned userspace | glibc | [Commands on the original bytes](evidence/f4/amd64-review-20261229/userspaces.json) |
| --- | --- | --- |
| AlmaLinux 9.9 | 2.34 | Both loaded. CLI help, application initialization, write and reread after restart passed. |
| Ubuntu 22.04 | 2.35 | Same operations passed. |
| Debian 11 | 2.31 | The loader refused both programs for missing `GLIBC_2.34`. This case is excluded from the supported profiles. |

Each container used the same amd64 6.18.64 kernel, a private temporary filesystem, an unprivileged user, no network, no capabilities and no host mounts. These observations do not qualify the distributions' own kernels or persistent volumes. A musl-only installation lacks the tested loader. No static distribution is claimed.

To repeat, set `pair` to the verified private directory. Use Docker on a trusted Linux amd64 host. The first command group fetches the three [pinned images](../tests/qualification/libc.py). The probe itself never pulls an image. Compare the reported kernel before reusing results.

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
python3 -B - <<'PY'
import subprocess, sys
sys.path.insert(0, "tests/qualification")
import libc
for name, (_, _, sha) in libc.IMAGES.items():
    image = "docker.io/library/" + name + "@sha256:" + sha
    subprocess.run(["docker", "pull", "--platform=linux/amd64", image], check=True)
PY
python3 -B tests/qualification/libc.py --linux "$pair/fons-fea5bee-linux-amd64.zip" --out "$trial/userspaces.json"
```

## Additional virtual boot test

The [guest report](evidence/f4/amd64-guest-20261229/reboot.json) covers two cold boots of the original Linux programs with Linux `6.12.117+deb13-cloud-amd64`, glibc 2.41 and a new ext4 disk under QEMU TCG. With networking disabled, UID 65534 requested CLI help and recorded one application write. After a clean unmount, a second VM process mounted the same disk and replayed the original operation. The entire receipt and the value matched. The record remained at revision 1. A repeat on a fresh disk produced the same report.

This checks an emulated kernel with a minimal initramfs. It leaves all nine measured profiles unchanged. It cannot establish a native Debian installation, a physical durability guarantee or a new kernel minimum.

To reproduce on Linux amd64, use an unprivileged account and the [F3 fixture](evidence/f3/amd64-recovery-20261226/diagnostics/e40f2b5-linux-media.json). Set the variables to the matching trusted inputs, including the QEMU data directory, SeaBIOS, compressed `virtio_blk.ko.xz`, static BusyBox, `ld-linux-x86-64.so.2` and `libc.so.6`. The [probe](../tests/qualification/reboot.py) checks the recorded input hashes before boot. Supply the same private `pair` as above. No Redis server is required.

```bash
set -euo pipefail
umask 077
trial=$(mktemp -d)
python3 -B tests/qualification/reboot.py --linux "$pair/fons-fea5bee-linux-amd64.zip" \
  --qemu "$qemu" --firmware "$firmware" --bios "$bios" --kernel "$kernel" --module "$module" \
  --busybox "$busybox" --mke2fs "$mke2fs" --loader "$loader" --libc "$libc" --out "$trial/reboot.json"
```

## Services and optional builds

[Original Linux](evidence/f3/amd64-preview-20261227/linux/f3.json) and [Windows](evidence/f3/amd64-preview-20261227/windows/f3.json) runs on `fea5bee` establish the following minimum measured combinations. These apply to explicit workspace builds. The private ZIP has a local CLI and a separate headless application.

| Component | Linux amd64 | Windows Server 2022 amd64 |
| --- | --- | --- |
| Primary and application data | SQLite 3.54.1 with PostgreSQL 17.12, or PostgreSQL 17.12 in both roles | Same two combinations |
| Redis | 8.0.2 with separate cache and fact processes | No native client qualification for this combination |
| Web | Chromium 154.0.8037.57, Node 24.19.0, npm 11.9.0 | Chromium 159.0.8154.59, Node 24.24.0, npm 11.21.3 |
| Management and shutdown | Local socket, permissions, SIGTERM and restart | Named pipe, SID and ACL checks, optional SCM service, stop and restart |
| Processor | `processor/v1` with Go 1.26.0 guest | Same guest. The pressure run uses a dedicated non-system fixed NTFS volume. |

The [dependency inventory](third-party.md) locks modernc SQLite v1.61.0 and libc v1.79.0, pgx v5.12.0, go-redis v9.23.0, wazero v1.12.0, React and React DOM 19.3.1. [Web SDK 1.0.0](web-v1.md) fixes the runtime and plugin artifacts. Node and npm are build tools. Browsers and database servers are external. The independent SDK exercise uses Python 3.12. Use the exact revisions in the linked reports when reproducing historical checks.

### F3 test machines

The [F3 resource budget](../tests/f3/budget.json) sets minimum host resources for reproducing the workspace and processor loads. The controllers record Node's `os.availableParallelism()` and `os.totalmem()`. Both profiles set `GOMAXPROCS=4`. The measurements below round memory down to whole MiB.

| Target | Required parallelism | Required memory | Reported parallelism | Reported memory |
| --- | ---: | ---: | ---: | ---: |
| [Linux amd64](evidence/f3/amd64-preview-20261227/linux/processors.json) | 4 | 8,192 MiB | 4 | 18,007 MiB |
| [Windows amd64](evidence/f3/amd64-preview-20261227/windows/processors.json) | 2 | 7,168 MiB | 4 | 16,378 MiB |

These thresholds apply to the test machines only. The [profile check](f4-production.md) compares software and platform attributes. Check CPU quotas, memory limits, durable storage, backup space and peak workload separately on each deployment.

For persistent data use private local slots, file locking and same-volume publication. See the [Windows service](f2-workspace.md#optional-windows-service) and [backup procedure](f3-recovery.md). LocalService was tested on an isolated runner. Review service identity and directory ownership in each deployment. [F3 budgets](f3-acceptance.md) and [extended measurements](f3-preview.md#extended) remain attached to their fixtures. No universal minimum RAM, disk size or capacity guarantee is inferred. Physical power loss, hardware media faults and production key recovery remain open.
