//go:build fons_data || fons_web

// Command fons-workspace composes the explicitly selected F2 services.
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
	"time"

	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
	"fons.dev/fons/internal/local"
	"fons.dev/fons/internal/workspace"
)

func main() {
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx, os.Args[1:]); err != nil {
		_ = json.NewEncoder(os.Stderr).Encode(fault.Public(err))
		os.Exit(1)
	}
}
func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("fons-workspace", flag.ContinueOnError)
	root := flags.String("root", "", "private workspace directory")
	listen := flags.String("listen", "127.0.0.1:0", "Web loopback endpoint")
	usage := func() error {
		fmt.Fprintln(os.Stderr, "fons-workspace {init|serve|call} -root DIR [-listen 127.0.0.1:0] [method]")
		return fault.New("INVALID_ARGUMENT", "workspace.usage")
	}
	if len(args) == 0 || flags.Parse(args[1:]) != nil || *root == "" {
		return usage()
	}
	dir, e := filepath.Abs(*root)
	if e != nil {
		return e
	}
	if args[0] == "serve" && flags.NArg() == 0 {
		return workspace.Serve(ctx, dir, *listen, os.Stdout)
	}
	if args[0] != "init" && args[0] != "call" {
		return usage()
	}
	raw, err := io.ReadAll(io.LimitReader(os.Stdin, controlwire.MaxFrame+1))
	if err != nil || len(raw) > controlwire.MaxFrame {
		return fault.New("RESOURCE_EXHAUSTED", "workspace.input")
	}
	if len(raw) == 0 {
		raw = []byte("{}")
	}
	if args[0] == "init" && flags.NArg() == 0 {
		var config workspace.Config
		if jsonwire.StrictDecode(raw, &config) != nil {
			return fault.New("INVALID_ARGUMENT", "workspace.bootstrap")
		}
		result, err := workspace.Init(ctx, dir, config)
		if err != nil {
			return err
		}
		return json.NewEncoder(os.Stdout).Encode(result)
	}
	if flags.NArg() != 1 || jsonwire.Validate(raw) != nil {
		return usage()
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, e := local.Dial(ctx, workspace.Location(dir))
	if e != nil {
		return fault.New("NOT_READY", "workspace.endpoint")
	}
	response, e := controlwire.Call(ctx, conn, flags.Arg(0), json.RawMessage(raw))
	if e != nil {
		return fault.New("COMMIT_UNKNOWN", "workspace.connection")
	}
	if !response.OK {
		return response.Error
	}
	return json.NewEncoder(os.Stdout).Encode(response.Result)
}
