# P4 Windows arm64 native probe

Status on the machine that produced this repository's other F0 evidence:
**blocked**. That host is Debian 12 on linux/amd64, so no native Windows
arm64 execution happened and no result may be reported.

## What is here

- `smoke/main.go` is a cross-platform probe that opens a pure-Go SQLite
  database, runs a real wasip1 guest through wazero, and checks deadline
  cancellation.
- `verify.ps1` refuses to run on a non-arm64 host, then runs the probe and
  writes `evidence/p4-windows-arm64.json`.

## Running it on the target

On a native Windows arm64 machine with Go installed:

```powershell
pwsh -File prototypes/f0/p4-windows-arm64/verify.ps1
```

The script exits with code 2 when the host is not Windows arm64, which keeps
the experiment blocked instead of silently reporting a pass. A successful run
writes the JSON evidence with `verdict: passed`.

## What has been verified elsewhere

- `GOOS=windows GOARCH=arm64 go build` succeeds for the probe. Compilation is
  not execution evidence and does not close this item.
- The same probe runs on linux/amd64 against the P2 guest, so the probe logic
  itself is exercised before it reaches the target hardware.
