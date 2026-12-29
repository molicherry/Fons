package main

import (
	"context"
	"errors"
	"flag"
	"os"

	"fons.dev/fons/sdk/host"
)

func start(ctx context.Context, c host.Config, p project, s settings, check bool) error {
	h, err := host.Open(ctx, c)
	if err != nil {
		return err
	}
	if flag.NArg() > 0 {
		return errors.Join(operate(ctx, h, flag.Args(), os.Stdin, os.Stdout), h.Close(context.Background()))
	}
	return errors.Join(serve(ctx, h, p, s, check, "", nil), h.Close(context.Background()))
}
