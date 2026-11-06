package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"io"
	"net"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

func TestManagementFrameBoundsAndTruncation(t *testing.T) {
	for _, length := range []int{1, channelFrameLimit} {
		payload := bytes.Repeat([]byte{'x'}, length)
		var frame bytes.Buffer
		if err := writeChannelFrame(&frame, payload); err != nil {
			t.Fatal(err)
		}
		decoded, err := readChannelFrame(&frame)
		if err != nil || !bytes.Equal(decoded, payload) {
			t.Fatalf("boundary %d did not round trip: %v", length, err)
		}
	}
	var tooLarge [4]byte
	binary.BigEndian.PutUint32(tooLarge[:], channelFrameLimit+1)
	for name, frame := range map[string][]byte{
		"zero":             {0, 0, 0, 0},
		"oversized":        tooLarge[:],
		"truncated-header": {0, 0},
		"truncated-body":   {0, 0, 0, 2, 'x'},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := readChannelFrame(bytes.NewReader(frame)); err == nil {
				t.Fatal("invalid frame was accepted")
			}
		})
	}
}

func TestManagementJSONRejectsAmbiguousMessages(t *testing.T) {
	for _, raw := range [][]byte{
		[]byte(`{"protocol":"fons-control/v1","protocol":"other"}`),
		[]byte(`{"protocol":"fons-control/v1"} {}`),
		[]byte(`{"protocol":"fons-control/v1","unexpected":1}`),
		[]byte(`{"PROTOCOL":"fons-control/v1","request_id":"r","method":"host.status","params":{}}`),
		[]byte(`null`),
		append([]byte(`{"protocol":"`), 0xff, '"', '}'),
	} {
		var request channelRequest
		if err := decodeChannelJSON(raw, &request); err == nil {
			t.Fatalf("invalid message accepted: %q", raw)
		}
	}
}

type memoryExchange struct {
	io.Reader
	io.Writer
}

func TestUnknownLocalProtocolDoesNotExecute(t *testing.T) {
	var input, output bytes.Buffer
	if err := writeChannelFrame(&input, []byte(`{"protocol":"future/v2","request_id":"r-1","method":"host.status","params":{}}`)); err != nil {
		t.Fatal(err)
	}
	if err := serveChannelRequest(memoryExchange{Reader: &input, Writer: &output}); err != nil {
		t.Fatal(err)
	}
	raw, err := readChannelFrame(&output)
	if err != nil {
		t.Fatal(err)
	}
	var response channelResponse
	if err := json.Unmarshal(raw, &response); err != nil {
		t.Fatal(err)
	}
	if response.OK || response.Result != nil || response.Error == nil || response.Error.Code != "UNSUPPORTED_VERSION" {
		t.Fatalf("unexpected response: %s", raw)
	}
}

func TestLocalChannelRequestResponse(t *testing.T) {
	out := map[string]any{}
	if err := channelProbe(out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["protocol"] != "fons-control/v1" {
		t.Fatalf("incomplete channel evidence: %v", out)
	}
}

type stalledListener struct {
	closed   chan struct{}
	accepted chan struct{}
	once     sync.Once
}

func (listener *stalledListener) Accept() (net.Conn, error) {
	<-listener.closed
	close(listener.accepted)
	return nil, net.ErrClosed
}
func (listener *stalledListener) Close() error {
	listener.once.Do(func() { close(listener.closed) })
	return nil
}
func (listener *stalledListener) Addr() net.Addr { return &net.UnixAddr{Name: "stalled", Net: "unix"} }

func TestLocalChannelDeadlineReleasesBlockedAcceptAndWrite(t *testing.T) {
	listener := &stalledListener{closed: make(chan struct{}), accepted: make(chan struct{})}
	client, peer := net.Pipe()
	defer peer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := channelExchange(ctx, listener, func(context.Context) (net.Conn, error) { return client, nil }, func(net.Conn) error { return nil }, []byte(`{}`))
	if err == nil || time.Since(start) > time.Second {
		t.Fatalf("blocked channel did not terminate within its budget: elapsed=%s err=%v", time.Since(start), err)
	}
	select {
	case <-listener.accepted:
	case <-time.After(time.Second):
		t.Fatal("the blocked Accept goroutine was not released")
	}
}

func TestSQLiteBackupRemainsAnIndependentSnapshot(t *testing.T) {
	out := map[string]any{}
	if err := sqliteProbe(out); err != nil {
		t.Fatal(err)
	}
	if out["backup_epoch_after_source_update"] != "epoch-1" || out["backup_integrity_check"] != "ok" {
		t.Fatalf("backup consistency not established: %v", out)
	}
}

func TestPublicationDoesNotReplaceAnExistingRelease(t *testing.T) {
	root := t.TempDir()
	staging, final := filepath.Join(root, "staging"), filepath.Join(root, "release")
	if err := os.Mkdir(staging, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(final, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(staging, "plugin.json"), []byte("new"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(final, "plugin.json"), []byte("old"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := publishDirectory(staging, final); err == nil {
		t.Fatal("existing immutable release replaced")
	}
	raw, err := os.ReadFile(filepath.Join(final, "plugin.json"))
	if err != nil || string(raw) != "old" {
		t.Fatalf("existing release changed: %q %v", raw, err)
	}
	if _, err := os.Stat(staging); err != nil {
		t.Fatalf("staging was lost after failure: %v", err)
	}
}

func TestPublicationAndOccupiedHandleBehavior(t *testing.T) {
	out := map[string]any{}
	if err := publishProbe(out); err != nil {
		t.Fatal(err)
	}
	if out["ok"] != true || out["existing_release_refused"] != true {
		t.Fatalf("incomplete publication evidence: %v", out)
	}
}

func TestLinuxOrCompilationCannotPassWindowsAcceptance(t *testing.T) {
	publication := map[string]any{"durability": map[string]any{"status": "passed"}}
	for _, platform := range [][2]string{{"linux", "amd64"}, {"windows", "amd64"}, {"linux", "arm64"}} {
		if got := nativeAcceptance(platform[0], platform[1], "candidate", "passed", publication); got["status"] != "blocked" {
			t.Fatalf("non-native run accepted: %v", got)
		}
	}
	if got := nativeAcceptance("windows", "arm64", "candidate", "failed", publication); got["status"] != "failed" {
		t.Fatalf("failed native probes accepted: %v", got)
	}
	if got := nativeAcceptance("windows", "arm64", "candidate", "passed", map[string]any{}); got["status"] != "blocked" {
		t.Fatalf("unverified durability accepted: %v", got)
	}
}

func TestProbeBufferCannotRecoverAfterExceedingBudget(t *testing.T) {
	buffer := probeBuffer{limit: 4}
	if _, err := buffer.Write([]byte("1234")); err != nil {
		t.Fatal(err)
	}
	if _, err := buffer.Write([]byte("5")); err == nil {
		t.Fatal("overflow accepted")
	}
	if _, err := buffer.Write(nil); err == nil {
		t.Fatal("overflow state was not sticky")
	}
	if buffer.Len() != 4 {
		t.Fatalf("buffer grew beyond its limit: %d", buffer.Len())
	}
}
