// This application is an independent Go module. It owns storage, policy and transport.
package main

import (
	"bufio"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

//go:embed fons.json
var metadata []byte

type project struct {
	Schema   string `json:"schema"`
	ID       string `json:"id"`
	Module   string `json:"module"`
	Template string `json:"template"`
	Revision uint32 `json:"revision"`
	SDK      string `json:"sdk"`
}

type settings struct {
	MaxLine int `json:"max_line_bytes"`
}

func readSettings(path string) (settings, error) {
	if path == "" {
		return settings{65536}, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return settings{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, 4097))
	var s settings
	if err != nil || len(data) > 4096 || host.Decode(data, &s) != nil || s.MaxLine < 1024 || s.MaxLine > 65536 {
		return s, errors.New("invalid settings")
	}
	return s, nil
}

type credential struct{}
type request struct {
	Action    string          `json:"action"`
	Token     string          `json:"token"`
	Name      string          `json:"name"`
	Operation string          `json:"operation_id"`
	Data      json.RawMessage `json:"data"`
}

type response struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

type session func(context.Context) (any, error)

func handle(ctx context.Context, h *host.Host, raw []byte, issue session) response {
	var r request
	if host.Decode(raw, &r) != nil {
		return response{Error: "INVALID_ARGUMENT"}
	}
	ctx = context.WithValue(ctx, credential{}, r.Token)
	var value any
	var err error
	switch r.Action {
	case "new":
		value, err = h.NewOperation(ctx, r.Name, r.Data)
	case "invoke":
		value, err = h.Invoke(ctx, r.Name, r.Operation, r.Data)
	case "result":
		value, err = h.Result(ctx, r.Name, r.Operation, r.Data)
	case "query":
		value, err = h.Query(ctx, r.Name, r.Data)
	case "session":
		if issue == nil {
			return response{Error: "INVALID_ARGUMENT"}
		}
		value, err = issue(ctx)
	default:
		return response{Error: "INVALID_ARGUMENT"}
	}
	if err == nil {
		return response{Value: value}
	}
	var e *fons.Error
	if errors.As(err, &e) {
		return response{Error: e.Code}
	}
	return response{Error: "INTERNAL"}
}

func serve(ctx context.Context, h *host.Host, project project, s settings, check bool, url string, issue session) error {
	out := json.NewEncoder(os.Stdout)
	ready := struct {
		ID       string `json:"id"`
		Revision uint32 `json:"revision"`
		Template string `json:"template"`
		SDK      string `json:"sdk"`
		Ready    bool   `json:"ready"`
		URL      string `json:"url,omitempty"`
	}{project.ID, project.Revision, project.Template, fons.SDK, true, url}
	if err := out.Encode(ready); err != nil || check {
		return err
	}
	scanner := bufio.NewScanner(os.Stdin)
	scanner.Buffer(make([]byte, 1024), s.MaxLine)
	for scanner.Scan() {
		if err := out.Encode(handle(ctx, h, scanner.Bytes(), issue)); err != nil {
			return err
		}
	}
	return scanner.Err()
}

func run(ctx context.Context) error {
	db := flag.String("db", "", "private SQLite database")
	config := flag.String("config", "", "operator settings")
	create := flag.Bool("create", false, "create a missing database")
	upgrade := flag.String("upgrade-from", "", "previous executable pin")
	check := flag.Bool("check", false, "verify startup and exit")
	flag.Parse()
	var p project
	if flag.NArg() != 0 && (*check || *create || *upgrade != "") || *db == "" || host.Decode(metadata, &p) != nil || p.SDK != fons.SDK {
		return errors.New("invalid application configuration")
	}
	s, err := readSettings(*config)
	if err != nil {
		return err
	}
	c := host.Config{AppID: p.ID, Database: *db, Revision: p.Revision, SDK: p.SDK, Create: *create,
		UpgradeFrom: *upgrade, Modules: modules(p.Revision)}
	if err = policy(&c, *check); err != nil {
		return err
	}
	return start(ctx, c, p, s, *check)
}

func main() {
	if err := run(context.Background()); err != nil {
		var e *fons.Error
		if errors.As(err, &e) {
			fmt.Fprintln(os.Stderr, e.Code, e.Reason)
		} else {
			fmt.Fprintln(os.Stderr, "startup or transport failed")
		}
		os.Exit(1)
	}
}
