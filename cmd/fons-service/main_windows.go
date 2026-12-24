//go:build windows && fons_service && (fons_data || fons_web)

// Command fons-service adapts the optional workspace to Windows SCM.
// Installation, service identity and access to a prepared root are explicit
// deployment choices. This program never registers or promotes itself.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"golang.org/x/sys/windows/svc"

	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/workspace"
)

// Keep diagnostics useful without forwarding paths, driver text or secrets
// to the system event log. SCM returns these codes with Win32 error 1066.
var errReadiness = errors.New("invalid service readiness")

func exitCode(err error) uint32 {
	switch {
	case errors.Is(err, os.ErrPermission):
		return 10
	case errors.Is(err, os.ErrNotExist):
		return 11
	case errors.Is(err, errReadiness):
		return 12
	}
	var public *fault.Error
	if errors.As(err, &public) {
		switch public.Reason {
		case "workspace.bootstrap":
			return 20
		case "workspace.config", "workspace.init", "workspace.lineage", "workspace.disabled":
			return 21
		case "workspace.owner":
			return 22
		case "workspace.migrations":
			return 23
		case "workspace.listen", "workspace.loopback":
			return 24
		case "plugin.private-directory", "plugin.integrity-failed", "plugin.artifact-missing":
			return 25
		case "module.inventory-mismatch", "module.release-mismatch", "control.schema", "binding.inventory-mismatch", "window.inventory", "window.retry-window-mismatch":
			return 26
		case "event.subscription", "event.replay-unavailable", "event.retiring":
			return 27
		case "workspace.route", "workspace.commit", "source.commit", "source.tuple", "source.epoch":
			return 28
		case "shutdown.timeout":
			return 30
		case "shutdown.unconfirmed":
			return 31
		case "shutdown.diagnostic":
			return 32
		}
		return 29
	}
	var driver interface{ Code() int }
	if errors.As(err, &driver) {
		return 40
	}
	return 1
}

type service struct{ root, listen string }
type readiness chan struct{}

func (r readiness) Write(b []byte) (int, error) {
	var v struct {
		Ready bool `json:"primary_ready"`
	}
	if json.Unmarshal(b, &v) != nil || !v.Ready {
		return 0, errReadiness
	}
	select {
	case r <- struct{}{}:
		return len(b), nil
	default:
		return 0, errReadiness
	}
}

func (s service) Execute(_ []string, requests <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	state := svc.Status{State: svc.StartPending, WaitHint: 15000, CheckPoint: 1}
	changes <- state
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	finished := make(chan error, 1)
	ready := make(readiness, 1)
	go func() { finished <- workspace.Serve(ctx, s.root, s.listen, ready) }()
	ticker := time.NewTicker(2 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case e := <-finished:
			if e != nil {
				return true, exitCode(e)
			}
			return false, 0
		case <-ready:
			if state.State == svc.StartPending {
				state = svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
				changes <- state
			}
		case <-ticker.C:
			if state.State == svc.StartPending || state.State == svc.StopPending {
				state.CheckPoint++
				changes <- state
			}
		case request, ok := <-requests:
			if !ok {
				requests = nil
				cancel()
				continue
			}
			switch request.Cmd {
			case svc.Stop, svc.Shutdown:
				if state.State != svc.StopPending {
					state = svc.Status{State: svc.StopPending, WaitHint: 5000, CheckPoint: 1}
					cancel()
					changes <- state
				}
			case svc.Interrogate:
				changes <- state
			}
		}
	}
}

func main() {
	name := flag.String("name", "", "registered SCM service name")
	root := flag.String("root", "", "absolute path of an initialized workspace")
	listen := flag.String("listen", "127.0.0.1:0", "Web loopback listener")
	flag.Parse()
	if flag.NArg() != 0 || !regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,79}$`).MatchString(*name) || !filepath.IsAbs(*root) || filepath.Clean(*root) != *root {
		flag.Usage()
		os.Exit(2)
	}
	if e := svc.Run(*name, service{*root, *listen}); e != nil {
		os.Exit(1)
	}
}
