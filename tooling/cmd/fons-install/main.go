// Command fons-install owns a private, single-operator deployment root.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"strings"

	"fons.dev/fons/tools/internal/format"
	"fons.dev/fons/tools/internal/install"
)

const usage = `Fons private application installer ` + format.Candidate + `
  fons-install install --root DIR --package ZIP --sha256 HEX [--expect SELECTION]
  fons-install status --root DIR
  fons-install run --root DIR [-- APPLICATION_ARGS...]
  fons-install upgrade --root DIR --expect SELECTION --package ZIP --sha256 HEX
  fons-install rollback --root DIR --expect SELECTION [--reconciled DATA_SHA256 --reference ID]
  fons-install uninstall --root DIR --expect SELECTION
Use a fresh private root on a local disk. Removal retains data and config.
To reinstall, supply the tombstone selection and the exact original package.`

func run(args []string) error {
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" {
		fmt.Println(usage)
		return nil
	}
	var q install.Request
	q.Action = args[0]
	f := flag.NewFlagSet(q.Action, flag.ContinueOnError)
	f.StringVar(&q.Root, "root", "", "private installation root")
	f.StringVar(&q.Package, "package", "", "application archive")
	f.StringVar(&q.SHA, "sha256", "", "independent archive digest")
	f.StringVar(&q.Expect, "expect", "", "current selection from status")
	f.StringVar(&q.Reconciled, "reconciled", "", "exact reconciled data digest")
	f.StringVar(&q.Reference, "reference", "", "external reconciliation reference")
	seen := map[string]bool{}
	for i := 1; i < len(args); i += 2 {
		if args[i] == "--" && q.Action == "run" && i+1 < len(args) {
			q.Args = args[i+1:]
			args = args[:i]
			break
		}
		name := strings.TrimPrefix(args[i], "--")
		if i+1 >= len(args) || args[i] == "--" || name == args[i] || seen[name] || args[i+1] == "" || strings.Contains(name, "=") {
			return errors.New("use unique --flag value pairs")
		}
		seen[name] = true
	}
	if err := f.Parse(args[1:]); err != nil {
		return err
	}
	if f.NArg() != 0 {
		return errors.New(usage)
	}
	status, err := install.Execute(q)
	if err != nil {
		return err
	}
	if q.Action == "run" {
		return nil
	}
	return json.NewEncoder(os.Stdout).Encode(status)
}

func main() {
	install.PrivateMode()
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "fons-install:", err)
		os.Exit(1)
	}
}
