// A standalone WASI command with no Host or runtime dependency.
package main

import (
	"encoding/json"
	"io"
	"os"

	"fons.dev/fons/internal/plugin/wasm/testdata/cost"
)

func main() {
	var request struct {
		ABI   string     `json:"abi"`
		ID    string     `json:"invocation_id"`
		Input cost.Value `json:"input"`
	}
	data, err := io.ReadAll(os.Stdin)
	if err != nil || json.Unmarshal(data, &request) != nil || request.ABI != "processor/v1" || request.ID == "" {
		os.Exit(1)
	}
	response := struct {
		ABI    string     `json:"abi"`
		ID     string     `json:"invocation_id"`
		OK     bool       `json:"ok"`
		Result cost.Value `json:"result"`
	}{request.ABI, request.ID, true, cost.Apply(request.Input)}
	if json.NewEncoder(os.Stdout).Encode(response) != nil {
		os.Exit(1)
	}
}
