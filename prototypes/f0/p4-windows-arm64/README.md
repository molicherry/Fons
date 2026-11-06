# P4 Windows arm64 native probe

English | [简体中文](../../../docs/f0-prototypes.zh-CN.md#windows-arm64-原生执行)

The [execution guide](../../../docs/f0-prototypes.md#native-windows-arm64) describes the native PowerShell command, candidate minimum OS, dependency lock, and architecture guards.

The probe covers SQLite initialize/read/write/backup, real Go guest imports and cancellation, a local Unix socket or Windows named pipe, immutable publication and occupied-file behaviour. Linux checks and a Windows arm64 cross-build do not close F0-E04. Windows directory durability remains explicitly blocked until the native publication protocol is validated; local API success is reported separately.

`verify.ps1` builds the guest itself and restores the caller's GOOS/GOARCH on failure as well as success. It refuses an emulated OS/process/compiler combination and records native guard information. See the guide for exit codes and original evidence collection.
