// Package cli translates local CLI arguments to the versioned management API.
package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"fons.dev/fons/internal/app"
	"fons.dev/fons/internal/control"
	"fons.dev/fons/internal/controlwire"
	"fons.dev/fons/internal/fault"
	"fons.dev/fons/internal/jsonwire"
)

const maxInput = 1048576

type backend struct {
	initialize     func(context.Context, string, app.Config) error
	run            func(context.Context, string, bool) error
	runProcessors  func(context.Context, string, bool) error
	request        func(context.Context, string, string, any) (controlwire.Response, error)
	migrateOffline func(context.Context, string, string, string, string) (control.Operation, error)
	backupOffline  func(context.Context, string, string, string) error
	restore        func(context.Context, string, string, string) error
	maintenance    func(context.Context, invocation) (any, error)
}

// Run writes human-readable output by default. With --json stdout contains one
// response document, including usage and local transport failures.
func Run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return run(ctx, args, stdin, stdout, stderr, backend{
		initialize: app.Initialize, run: app.Run, runProcessors: app.RunProcessors, request: app.Request,
		migrateOffline: app.MigrateOffline,
		backupOffline:  app.OfflineBackup, restore: app.Restore, maintenance: processorMaintenance,
	})
}

type invocation struct {
	command string
	flags   map[string]string
	config  string
	json    bool
	help    bool
}

func parse(args []string) (invocation, error) {
	inv := invocation{flags: map[string]string{}, config: "fons.json"}
	var words []string
	seen := map[string]bool{}
	booleans := map[string]bool{"json": true, "help": true, "recovery": true, "offline": true}
	if app.ProcessorSupport {
		booleans["processors"] = true
	}
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "-h" {
			a = "--help"
		}
		if !strings.HasPrefix(a, "--") {
			if strings.HasPrefix(a, "-") {
				return inv, invalid("cli.unknown-option")
			}
			words = append(words, a)
			continue
		}
		name, value, equals := strings.Cut(strings.TrimPrefix(a, "--"), "=")
		if name == "" || seen[name] {
			return inv, invalid("cli.repeated-option")
		}
		seen[name] = true
		if booleans[name] {
			if equals {
				return inv, invalid("cli.boolean-value")
			}
			inv.flags[name] = "true"
		} else {
			if !equals {
				if i+1 >= len(args) || strings.HasPrefix(args[i+1], "--") {
					return inv, invalid("cli.missing-value")
				}
				i++
				value = args[i]
			}
			if value == "" {
				return inv, invalid("cli.empty-value")
			}
			inv.flags[name] = value
		}
	}
	inv.json = seen["json"]
	inv.help = seen["help"]
	if value, ok := inv.flags["config"]; ok {
		inv.config = value
	}
	inv.command = strings.Join(words, " ")
	allowed := map[string]string{
		"init": "app-id database location", "start": "recovery", "stop": "timeout-ms",
		"status": "module", "doctor": "", "module preview": "module desired",
		"module set":    "module desired expected-revision operation-id cascade-input wait-ms",
		"operation get": "operation-id", "command window": "command contract-version input",
		"command new-id": "command contract-version input", "command invoke": "command contract-version operation-id input",
		"command result": "command operation-id input", "query invoke": "query contract-version input",
		"database migrate": "source owner operation-id offline",
		"database backup":  "out operation-id",
		"database restore": "bundle location",
	}
	if app.ProcessorSupport {
		allowed["start"] += " processors"
		allowed["database backup"] += " from-release"
		allowed["database restore"] += " manifest-pin"
		allowed["database upgrade"] = "bundle location from-release manifest-pin"
		allowed["database rollback"] = "bundle location to-release manifest-pin"
		allowed["plugin status"] = ""
		allowed["plugin apply"] = "input"
	}
	options, ok := allowed[inv.command]
	if !ok && !(inv.help && inv.command == "") {
		return inv, invalid("cli.unknown-command")
	}
	valid := map[string]bool{"config": true, "json": true, "help": true}
	for _, name := range strings.Fields(options) {
		valid[name] = true
	}
	for name := range inv.flags {
		if !valid[name] {
			return inv, invalid("cli.unknown-option")
		}
	}
	return inv, nil
}

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, b backend) int {
	inv, err := parse(args)
	if err != nil {
		// Preserve --json even if an earlier usage error stopped argument parsing.
		for _, a := range args {
			if a == "--json" {
				inv.json = true
			}
		}
		return outputError(stdout, stderr, inv.json, err)
	}
	if inv.help {
		usage := helpText
		if app.ProcessorSupport {
			usage += "\n\nstart --processors [--recovery] (upgrades this database to schema 2)\nplugin status\nplugin apply --input PATH\ndatabase backup --out PATH --operation-id ID [--from-release SHA256]\ndatabase restore --bundle PATH --location PATH [--manifest-pin SHA256]\ndatabase upgrade --bundle PATH --location PATH --from-release SHA256 --manifest-pin SHA256\ndatabase rollback --bundle PATH --location PATH --to-release SHA256 --manifest-pin SHA256"
		}
		if inv.json {
			return output(stdout, stderr, true, success(map[string]any{"usage": usage}))
		}
		_, err = fmt.Fprintln(stdout, usage)
		if err != nil {
			return 1
		}
		return 0
	}
	require := func(names ...string) error {
		for _, name := range names {
			if _, ok := inv.flags[name]; !ok {
				return invalid("cli.missing-option")
			}
		}
		return nil
	}
	if app.ProcessorSupport && b.maintenance != nil {
		switch inv.command {
		case "database backup", "database restore", "database upgrade", "database rollback":
			result, e := b.maintenance(ctx, inv)
			if e != nil {
				return outputError(stdout, stderr, inv.json, e)
			}
			return output(stdout, stderr, inv.json, success(result))
		}
	}
	var method string
	params := map[string]any{}
	var waitMS int64
	switch inv.command {
	case "init":
		if err = require("app-id", "database", "location"); err != nil {
			break
		}
		if inv.flags["database"] != "sqlite" {
			err = invalid("cli.database")
			break
		}
		if !validID(inv.flags["app-id"], 255) {
			err = invalid("cli.app-id")
			break
		}
		err = b.initialize(ctx, inv.config, app.Config{Version: "fons-bootstrap/v1", AppID: inv.flags["app-id"], Database: "sqlite", Location: inv.flags["location"]})
		if err == nil {
			return output(stdout, stderr, inv.json, success(map[string]any{"state": "initialized"}))
		}
	case "start":
		start := b.run
		if app.ProcessorSupport && inv.flags["processors"] == "true" {
			start = b.runProcessors
		}
		err = start(ctx, inv.config, inv.flags["recovery"] == "true")
		if err == nil {
			return output(stdout, stderr, inv.json, success(map[string]any{"state": "stopped"}))
		}
	case "stop":
		if err = require("timeout-ms"); err != nil {
			break
		}
		if _, err = decimal(inv.flags["timeout-ms"], 1, 60000); err != nil {
			break
		}
		method = "host.stop"
		params["timeout_ms"] = inv.flags["timeout-ms"]
	case "status":
		method = "host.status"
		if id, ok := inv.flags["module"]; ok {
			if !validID(id, 255) {
				err = invalid("cli.module-id")
				break
			}
			params["module_id"] = id
		}
	case "doctor":
		method = "host.doctor"
	case "module preview", "module set":
		if err = require("module", "desired"); err != nil {
			break
		}
		if !validID(inv.flags["module"], 255) {
			err = invalid("cli.module-id")
			break
		}
		desired := inv.flags["desired"]
		if desired != "enabled" && desired != "disabled" {
			err = invalid("cli.desired")
			break
		}
		if inv.command == "module preview" && desired != "disabled" {
			err = invalid("cli.preview-desired")
			break
		}
		params["module_id"] = inv.flags["module"]
		params["desired"] = desired
		if inv.command == "module preview" {
			method = "module.preview"
			break
		}
		if err = require("expected-revision", "operation-id"); err != nil {
			break
		}
		if _, err = decimal(inv.flags["expected-revision"], 1, 9223372036854775807); err != nil {
			break
		}
		if !validID(inv.flags["operation-id"], 128) {
			err = invalid("cli.operation-id")
			break
		}
		params["expected_revision"] = inv.flags["expected-revision"]
		params["operation_id"] = inv.flags["operation-id"]
		if path, ok := inv.flags["cascade-input"]; ok {
			var raw json.RawMessage
			raw, err = readInput(path, stdin)
			if err != nil {
				break
			}
			if len(raw) == 0 || raw[0] != '[' {
				err = invalid("cli.cascade-input")
				break
			}
			params["cascade"] = raw
		}
		if value, ok := inv.flags["wait-ms"]; ok {
			waitMS, err = decimal(value, 1, 60000)
			if err != nil {
				break
			}
		}
		method = "module.set"
	case "operation get":
		if err = require("operation-id"); err != nil {
			break
		}
		if !validID(inv.flags["operation-id"], 128) {
			err = invalid("cli.operation-id")
			break
		}
		method = "operation.get"
		params["operation_id"] = inv.flags["operation-id"]
	case "command window", "command new-id", "command invoke", "command result", "query invoke":
		idName := "command"
		if inv.command == "query invoke" {
			idName = "query"
		}
		if err = require(idName, "input"); err != nil {
			break
		}
		if !validID(inv.flags[idName], 255) {
			err = invalid("cli.entry-id")
			break
		}
		if inv.command != "command result" {
			if err = require("contract-version"); err != nil {
				break
			}
			params["contract_version"] = inv.flags["contract-version"]
		}
		if inv.command == "command invoke" || inv.command == "command result" {
			if err = require("operation-id"); err != nil {
				break
			}
			if !validID(inv.flags["operation-id"], 128) {
				err = invalid("cli.operation-id")
				break
			}
			params["operation_id"] = inv.flags["operation-id"]
		}
		var raw json.RawMessage
		raw, err = readInput(inv.flags["input"], stdin)
		if err != nil {
			break
		}
		if len(raw) == 0 || raw[0] != '{' {
			err = invalid("cli.input-object")
			break
		}
		if inv.command == "query invoke" {
			method = "query.invoke"
			params["query_id"] = inv.flags["query"]
			params["input"] = raw
			break
		}
		params["command_id"] = inv.flags["command"]
		if inv.command == "command result" {
			params["target"] = raw
		} else {
			params["input"] = raw
		}
		switch inv.command {
		case "command invoke", "command result":
			if inv.command == "command invoke" {
				method = "command.invoke"
			} else {
				method = "command.result"
			}
		default:
			method = "command.window"
		}
	case "plugin status":
		method = "plugin.status"
	case "plugin apply":
		if err = require("input"); err != nil {
			break
		}
		var raw json.RawMessage
		raw, err = readInput(inv.flags["input"], stdin)
		if err != nil {
			break
		}
		if len(raw) > 65536 || jsonwire.StrictDecode(raw, &params) != nil {
			err = invalid("cli.plugin-input")
			break
		}
		method = "plugin.apply"
	case "database migrate":
		if err = require("source", "owner", "operation-id"); err != nil {
			break
		}
		if !validID(inv.flags["source"], 255) || !validID(inv.flags["owner"], 255) || !validID(inv.flags["operation-id"], 128) {
			err = invalid("cli.migration-id")
			break
		}
		if inv.flags["offline"] == "true" {
			var op control.Operation
			op, err = b.migrateOffline(ctx, inv.config, inv.flags["source"], inv.flags["owner"], inv.flags["operation-id"])
			if err == nil {
				code := output(stdout, stderr, inv.json, success(op))
				if code == 0 && op.State != "succeeded" {
					return 6 // An accepted/pending maintenance record is not completion.
				}
				return code
			}
			break
		}
		method = "database.migrate"
		params["source_id"] = inv.flags["source"]
		params["owner"] = inv.flags["owner"]
		params["operation_id"] = inv.flags["operation-id"]
	case "database backup":
		if err = require("out", "operation-id"); err != nil {
			break
		}
		if !validID(inv.flags["operation-id"], 128) {
			err = invalid("cli.operation-id")
			break
		}
		err = b.backupOffline(ctx, inv.config, inv.flags["out"], inv.flags["operation-id"])
		if err == nil {
			return output(stdout, stderr, inv.json, success(map[string]any{"operation_id": inv.flags["operation-id"], "state": "succeeded", "effective": true}))
		}
	case "database restore":
		if err = require("bundle", "location"); err != nil {
			break
		}
		err = b.restore(ctx, inv.flags["bundle"], inv.config, inv.flags["location"])
		if err == nil {
			return output(stdout, stderr, inv.json, success(map[string]any{"state": "restored"}))
		}
	}
	if err != nil {
		return outputError(stdout, stderr, inv.json, err)
	}
	response, err := b.request(ctx, inv.config, method, params)
	if err != nil {
		return outputError(stdout, stderr, inv.json, err)
	}
	if inv.command == "command new-id" && response.OK {
		var metadata struct {
			WindowEpoch string `json:"window_epoch"`
			NowMS       string `json:"now_ms"`
		}
		if err = json.Unmarshal(response.Result, &metadata); err != nil {
			return outputError(stdout, stderr, inv.json, fault.New("INTERNAL", "command.invalid-window"))
		}
		if len(metadata.WindowEpoch) != 32 || strings.Trim(metadata.WindowEpoch, "0123456789abcdef") != "" || len(metadata.NowMS) != 13 {
			return outputError(stdout, stderr, inv.json, fault.New("INTERNAL", "command.invalid-window"))
		}
		if _, err = decimal(metadata.NowMS, 0, 9999999999999); err != nil {
			return outputError(stdout, stderr, inv.json, fault.New("INTERNAL", "command.invalid-window"))
		}
		var nonce [16]byte
		if _, err = rand.Read(nonce[:]); err != nil {
			return outputError(stdout, stderr, inv.json, fault.New("INTERNAL", "command.id-generation"))
		}
		response.Result, _ = json.Marshal(map[string]any{"operation_id": metadata.WindowEpoch + "." + metadata.NowMS + "." + hex.EncodeToString(nonce[:]), "window_epoch": metadata.WindowEpoch, "issued_at": metadata.NowMS})
	}
	if inv.command == "module set" && waitMS > 0 && response.OK {
		response, err = waitOperation(ctx, b, inv.config, inv.flags["operation-id"], time.Duration(waitMS)*time.Millisecond, response)
		if err != nil {
			return outputError(stdout, stderr, inv.json, err)
		}
		if !operationTerminal(response) {
			_ = output(stdout, stderr, inv.json, response)
			return 6
		}
	}
	return output(stdout, stderr, inv.json, response)
}

func waitOperation(ctx context.Context, b backend, config, id string, budget time.Duration, last controlwire.Response) (controlwire.Response, error) {
	if operationTerminal(last) {
		return last, nil
	}
	waitCtx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-waitCtx.Done():
			if ctx.Err() != nil {
				return last, ctx.Err()
			}
			return last, nil
		case <-ticker.C:
			response, err := b.request(waitCtx, config, "operation.get", map[string]any{"operation_id": id})
			if err != nil {
				if ctx.Err() == nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) || waitCtx.Err() != nil) {
					return last, nil
				}
				return last, err
			}
			last = response
			if operationTerminal(last) {
				return last, nil
			}
		}
	}
}

func operationTerminal(response controlwire.Response) bool {
	if !response.OK {
		return true
	}
	var result struct {
		State string `json:"state"`
	}
	if json.Unmarshal(response.Result, &result) != nil {
		return true
	}
	return result.State == "succeeded" || result.State == "failed"
}

func readInput(path string, stdin io.Reader) (json.RawMessage, error) {
	var r io.Reader = stdin
	if path != "-" {
		f, err := os.Open(path)
		if err != nil {
			return nil, invalid("cli.input-unreadable")
		}
		defer f.Close()
		r = f
	}
	data, err := io.ReadAll(io.LimitReader(r, maxInput+1))
	if err != nil {
		return nil, invalid("cli.input-read")
	}
	if len(data) > maxInput {
		return nil, invalid("cli.input-size")
	}
	// Strict decoding runs before any RPC, so duplicate keys cannot acquire an
	// operation identity or cause an effect through implementation differences.
	if _, err = jsonwire.Canonical(data); err != nil {
		return nil, invalid("cli.input-json")
	}
	return json.RawMessage(strings.TrimSpace(string(data))), nil
}

func decimal(value string, min, max int64) (int64, error) {
	if value == "" || (len(value) > 1 && value[0] == '0') || strings.Trim(value, "0123456789") != "" {
		return 0, invalid("cli.integer")
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < min || n > max {
		return 0, invalid("cli.integer")
	}
	return n, nil
}
func validID(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}
func invalid(reason string) *fault.Error { return fault.New("INVALID_ARGUMENT", reason) }

func success(result any) controlwire.Response {
	data, _ := json.Marshal(result)
	return controlwire.Response{Protocol: "fons-control/v1", RequestID: controlwire.ID(), OK: true, Result: data}
}
func outputError(stdout, stderr io.Writer, jsonMode bool, err error) int {
	public := fault.Public(err)
	id := controlwire.ID()
	public.RequestID = id
	response := controlwire.Response{Protocol: "fons-control/v1", RequestID: id, Error: public, Result: json.RawMessage("null")}
	return output(stdout, stderr, jsonMode, response)
}
func output(stdout, stderr io.Writer, jsonMode bool, response controlwire.Response) int {
	if jsonMode {
		if response.Result == nil {
			response.Result = json.RawMessage("null")
		}
		if err := json.NewEncoder(stdout).Encode(response); err != nil {
			return 1
		}
	} else if response.OK {
		var v any
		if err := json.Unmarshal(response.Result, &v); err != nil {
			return 1
		}
		if err := human(stdout, v, ""); err != nil {
			return 1
		}
	} else {
		public := response.Error
		if public == nil {
			public = fault.New("INTERNAL", "protocol.missing-error")
		}
		if _, err := fmt.Fprintf(stderr, "%s: %s (%s; retry=%s)\n", public.Code, public.Message, public.Reason, public.Retry); err != nil {
			return 1
		}
	}
	if !response.OK {
		if response.Error == nil {
			return 1
		}
		return codeExit(response.Error.Code)
	}
	var state struct {
		State     string `json:"state"`
		ErrorCode string `json:"error_code"`
	}
	if json.Unmarshal(response.Result, &state) == nil && state.State == "failed" {
		if state.ErrorCode != "" {
			return codeExit(state.ErrorCode)
		}
		return 1
	}
	return 0
}
func codeExit(code string) int {
	switch code {
	case "INVALID_ARGUMENT", "UNSUPPORTED_VERSION":
		return 2
	case "UNAUTHENTICATED", "FORBIDDEN":
		return 3
	case "CONFLICT", "STALE_PLAN":
		return 4
	case "NOT_READY", "OWNERSHIP_LOST", "DEPENDENCY_BLOCKED":
		return 5
	case "COMMIT_UNKNOWN":
		return 6
	default:
		return 1
	}
}
func human(w io.Writer, value any, prefix string) error {
	// JSON indentation provides readable nested status output without exposing
	// internal Go field names or turning decimal strings into lossy numbers.
	data, err := json.MarshalIndent(value, prefix, "  ")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(w, string(data))
	return err
}

const helpText = `Usage: fons [--config PATH] [--json] COMMAND [OPTIONS]

init --app-id ID --database sqlite --location PATH
start [--recovery]
stop --timeout-ms N
status [--module ID]
doctor
module preview --module ID --desired disabled
module set --module ID --desired enabled|disabled --expected-revision R --operation-id ID [--cascade-input PATH] [--wait-ms N]
operation get --operation-id ID
command window|new-id --command ID --contract-version V --input PATH
command invoke --command ID --contract-version V --operation-id ID --input PATH
command result --command ID --operation-id ID --input PATH
query invoke --query ID --contract-version V --input PATH
database migrate --source ID --owner ID --operation-id ID [--offline]
database backup --out PATH --operation-id ID
database restore --bundle PATH --location PATH

Use --input - to read JSON from stdin. Keep the same operation ID and input when retrying.
command new-id explicitly allocates an ID; it never executes the command.
Backup and restore are offline maintenance; stop the Host first. Restore requires a new database and config.`
