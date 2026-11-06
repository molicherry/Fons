//go:build windows

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"

	"github.com/Microsoft/go-winio"
	"golang.org/x/sys/windows"
)

func channelTransport() string { return "windows-named-pipe" }
func channelIdentityBoundary() string {
	return "explicit current-user SID and SYSTEM ACL; remote pipe clients rejected"
}

func localChannelRoundTrip(ctx context.Context, request []byte) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, err
	}
	var nonce [16]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	path := `\\.\pipe\fons-f0-` + hex.EncodeToString(nonce[:])
	// go-winio v0.6.2 also applies FILE_PIPE_REJECT_REMOTE_CLIENTS.
	listener, err := winio.ListenPipe(path, &winio.PipeConfig{
		SecurityDescriptor: fmt.Sprintf("D:P(A;;GA;;;%s)(A;;GA;;;SY)", user.User.Sid.String()),
		InputBufferSize:    4096,
		OutputBufferSize:   4096,
	})
	if err != nil {
		return nil, err
	}
	return channelExchange(ctx, listener, func(ctx context.Context) (net.Conn, error) {
		return winio.DialPipeContext(ctx, path)
	}, func(net.Conn) error { return nil }, request)
}
