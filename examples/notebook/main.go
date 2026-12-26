package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"sync/atomic"
	"time"

	fons "fons.dev/fons/sdk/go"
	"fons.dev/fons/sdk/host"
)

type credential struct{}

type policy struct {
	editor, reader string
	expires        time.Time
	revoked        atomic.Bool
}

var denied = errors.New("denied")

func newPolicy(editor, reader string) (*policy, error) {
	if len(editor) != 64 || len(reader) != 64 || editor == reader {
		return nil, denied
	}
	return &policy{editor: editor, reader: reader, expires: time.Now().Add(time.Hour)}, nil
}

func (p *policy) authenticate(ctx context.Context) (fons.Principal, error) {
	key, _ := ctx.Value(credential{}).(string)
	if time.Now().Before(p.expires) {
		if subtle.ConstantTimeCompare([]byte(key), []byte(p.editor)) == 1 && !p.revoked.Load() {
			return fons.Principal{Name: "writer", Role: "editor"}, nil
		}
		if subtle.ConstantTimeCompare([]byte(key), []byte(p.reader)) == 1 {
			return fons.Principal{Name: "viewer", Role: "reader"}, nil
		}
	}
	return fons.Principal{}, denied
}

func (p *policy) authorize(_ context.Context, user fons.Principal, a fons.Action) error {
	if !time.Now().Before(p.expires) {
		return denied
	}
	if user.Role == "editor" && !p.revoked.Load() {
		return nil
	}
	if user.Role != "reader" || a.Kind == "command" {
		return denied
	}
	// The scope comes from validation or from the original receipt.
	if a.Command == batch {
		var t targets
		if host.Decode(a.Target, &t) != nil || len(t.IDs) == 0 {
			return denied
		}
		for _, id := range t.IDs {
			if id == "private" {
				return denied
			}
		}
		return nil
	}
	var t target
	if host.Decode(a.Target, &t) != nil || t.ID == "private" || t.ID == "" {
		return denied
	}
	return nil
}

func config(db string, p *policy) host.Config {
	return host.Config{
		AppID: "notebook", Database: db, Revision: appRevision, SDK: requiredSDK, Modules: modules(),
		Authenticate: p.authenticate, Authorize: p.authorize,
	}
}

type request struct {
	Action    string          `json:"action"`
	Name      string          `json:"name"`
	Token     string          `json:"token"`
	Operation string          `json:"operation_id"`
	Data      json.RawMessage `json:"data"`
	Timeout   int             `json:"timeout_ms"`
}

type response struct {
	Value any         `json:"value,omitempty"`
	Error *fons.Error `json:"error,omitempty"`
}

func failure(err error) response {
	var e *fons.Error
	if errors.As(err, &e) && e.RequestID != "" {
		return response{Error: e}
	}
	var b [16]byte
	rand.Read(b[:])
	code, msg := "INVALID_ARGUMENT", "Invalid request"
	if errors.Is(err, denied) {
		code, msg = "UNAUTHENTICATED", "Identity required"
	}
	return response{Error: &fons.Error{Code: code, Message: msg, RequestID: hex.EncodeToString(b[:]), Retry: "never"}}
}

type presentation struct {
	url     string
	session func(context.Context, request) (any, error)
}

func handle(ctx context.Context, h *host.Host, line []byte) response {
	return dispatch(ctx, h, line, presentation{})
}
func dispatch(ctx context.Context, h *host.Host, line []byte, web presentation) response {
	var r request
	if err := host.Decode(line, &r); err != nil || r.Timeout < 0 || r.Timeout > 3000 {
		return failure(invalid())
	}
	if r.Timeout > 0 {
		timeout, cancel := context.WithTimeout(ctx, time.Duration(r.Timeout)*time.Millisecond)
		defer cancel()
		ctx = timeout
	}
	ctx = context.WithValue(ctx, credential{}, r.Token)
	var value any
	var err error
	switch r.Action {
	case "session", "revoke":
		if web.session == nil {
			return failure(invalid())
		}
		value, err = web.session(ctx, r)
	case "new":
		value, err = h.NewOperation(ctx, r.Name, r.Data)
	case "invoke":
		value, err = h.Invoke(ctx, r.Name, r.Operation, r.Data)
	case "query":
		value, err = h.Query(ctx, r.Name, r.Data)
	case "result":
		value, err = h.Result(ctx, r.Name, r.Operation, r.Data)
	default:
		err = invalid()
	}
	if err != nil {
		return failure(err)
	}
	return response{Value: value}
}

func serve(ctx context.Context, h *host.Host, in io.Reader, out io.Writer, web presentation) error {
	enc := json.NewEncoder(out)
	if err := enc.Encode(map[string]any{"ready": true, "url": web.url, "revision": appRevision, "sdk": fons.SDK, "goroutines": runtime.NumGoroutine()}); err != nil {
		return err
	}
	scan := bufio.NewScanner(in)
	scan.Buffer(make([]byte, 4096), 64<<10)
	for scan.Scan() {
		if err := enc.Encode(dispatch(ctx, h, scan.Bytes(), web)); err != nil {
			return err
		}
	}
	if err := scan.Err(); err != nil {
		return err
	}
	// Only the idle probe opts into a final observation. Readiness may
	// still include short-lived SQL cancellation watchers from startup.
	if web.url == "" && os.Getenv("NOTEBOOK_IDLE_REPORT") == "1" {
		return enc.Encode(map[string]int{"goroutines": runtime.NumGoroutine()})
	}
	return nil
}

func run(ctx context.Context) error {
	db := flag.String("db", "", "database in an existing private directory")
	create := flag.Bool("create", false, "initialize an absent database")
	upgrade := flag.String("upgrade-from", "", "previous binary pin for an offline upgrade")
	flag.Parse()
	p, err := newPolicy(os.Getenv("NOTEBOOK_EDITOR"), os.Getenv("NOTEBOOK_READER"))
	if err != nil {
		return err
	}
	c := config(*db, p)
	c.Create, c.UpgradeFrom = *create, *upgrade
	return start(ctx, c, p)
}

func headless(ctx context.Context, c host.Config) error {
	h, err := host.Open(ctx, c)
	if err != nil {
		return err
	}
	err = serve(ctx, h, os.Stdin, os.Stdout, presentation{})
	return errors.Join(err, h.Close(context.Background()))
}

func main() {
	if err := run(context.Background()); err != nil {
		var e *fons.Error
		if errors.As(err, &e) {
			fmt.Fprintln(os.Stderr, e.Code, e.Reason)
		} else {
			fmt.Fprintln(os.Stderr, "notebook stopped")
		}
		os.Exit(1)
	}
}
