//go:build fons_recovery && fons_data && fons_web && (linux || windows)

// Command fons-recovery handles offline maintenance of the optional workspace.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/workspace"
)

func main() {
	workspace.ConfigureCommandOutput()
	if len(os.Args) == 1 || os.Args[1] == "-h" || os.Args[1] == "--help" {
		fmt.Println(`fons-recovery backup -root DIR -bundle NEW -host EXE -key-id ID -operation ID -writers-stopped
    [-pin-out NEW_PRIVATE_DIRECTORY]
fons-recovery verify -bundle DIR -key-id ID -pin sha256:... [-host EXE]
fons-recovery restore -root NEW -bundle DIR -key-id ID -pin sha256:... -operation ID -writers-stopped [-host EXE]
    [-evidence PRIVATE_RECEIPTS_FILE -evidence-pin sha256:...]

fons-recovery purge-copy -root NEW -bundle DIR -host EXE -key-id ID -pin sha256:... -operation ID
    -writers-stopped -owner example.transform -storage ID -expect-rows COUNT

fons-recovery check-restore -root COPY -bundle DIR -key-id ID -pin sha256:... -operation ID -writers-stopped
    Repeat the exact flags of restore or purge-copy on an unused, isolated copy.
    Success returns the original publication report without activating the Host.

Supply the separate 32-byte recovery key as hex in FONS_RECOVERY_KEY.
Restore uses fresh, isolated target services. Never reuse source endpoints.`)
		return
	}
	if err := run(os.Args[1:]); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(fault.Public(err))
		os.Exit(1)
	}
}
func run(args []string) error {
	var req workspace.RecoveryRequest
	f := flag.NewFlagSet("fons-recovery", flag.ContinueOnError)
	f.SetOutput(io.Discard)
	f.StringVar(&req.Root, "root", "", "workspace")
	f.StringVar(&req.Bundle, "bundle", "", "recovery set")
	f.StringVar(&req.Host, "host", "", "source executable")
	f.StringVar(&req.Pin, "pin", "", "trusted manifest digest")
	f.StringVar(&req.PinOut, "pin-out", "", "separate new directory for manifest.sha256")
	f.StringVar(&req.Operation, "operation", "", "maintenance operation")
	f.StringVar(&req.KeyID, "key-id", "", "key version")
	f.StringVar(&req.Evidence, "evidence", "", "external receipts")
	f.StringVar(&req.EvidencePin, "evidence-pin", "", "trusted external receipt digest")
	f.StringVar(&req.PurgeOwner, "owner", "", "purge-copy owner")
	f.StringVar(&req.PurgeStorage, "storage", "", "purge-copy storage identity")
	f.StringVar(&req.PurgeCount, "expect-rows", "", "purge-copy expected record count")
	f.BoolVar(&req.Stopped, "writers-stopped", false, "all writers and external dispatch stopped")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return fault.New("INVALID_ARGUMENT", "recovery.usage")
	}
	for _, p := range []*string{&req.Root, &req.Bundle, &req.Host, &req.Evidence, &req.PinOut} {
		if *p != "" {
			abs, e := filepath.Abs(*p)
			if e != nil {
				return e
			}
			*p = abs
		}
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	report, e := workspace.RunRecovery(ctx, args[0], req)
	if e != nil {
		return e
	}
	return json.NewEncoder(os.Stdout).Encode(report)
}
