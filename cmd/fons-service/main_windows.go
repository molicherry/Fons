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

	"fons.dev/fons/internal/workspace"
)

type service struct{ root, listen string }
type readiness chan struct{}

func (r readiness) Write(b []byte) (int, error) {
	var v struct {
		Ready bool `json:"primary_ready"`
	}
	if json.Unmarshal(b, &v) != nil || !v.Ready {
		return 0, errors.New("workspace not ready")
	}
	select {
	case r <- struct{}{}:
		return len(b), nil
	default:
		return 0, errors.New("duplicate readiness")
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
				return true, 1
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
