package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"golang.org/x/sys/unix"

	"cloudvault/internal/api"
	"cloudvault/internal/config"
	"cloudvault/internal/diag"
)

// listenControlSocket creates a 0600 Unix domain socket at sockPath and wraps
// the listener to enforce SO_PEERCRED UID verification on every connection.
func listenControlSocket(sockPath string) (net.Listener, func(), error) {
	if sockPath == "" || !filepath.IsAbs(sockPath) {
		return nil, nil, fmt.Errorf("control socket path must be absolute: %q", sockPath)
	}
	if err := os.MkdirAll(filepath.Dir(sockPath), 0o700); err != nil {
		return nil, nil, fmt.Errorf("creating control socket directory: %w", err)
	}
	if err := prepareControlSocketPath(sockPath); err != nil {
		return nil, nil, err
	}

	ln, err := net.Listen("unix", sockPath)
	if err != nil {
		return nil, nil, fmt.Errorf("listening on control socket %s: %w", sockPath, err)
	}
	if err := os.Chmod(sockPath, 0o600); err != nil {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, nil, fmt.Errorf("setting permissions on control socket %s: %w", sockPath, err)
	}

	uid := os.Geteuid()
	if uid < 0 {
		_ = ln.Close()
		_ = os.Remove(sockPath)
		return nil, nil, errors.New("invalid effective UID")
	}

	wrapped := &peerCredListener{
		Listener:   ln,
		allowedUID: uint32(uid),
	}

	var once sync.Once
	cleanup := func() {
		once.Do(func() {
			_ = wrapped.Close()
			if info, statErr := os.Lstat(sockPath); statErr == nil && info.Mode()&os.ModeSocket != 0 {
				_ = os.Remove(sockPath)
			}
		})
	}
	return wrapped, cleanup, nil
}

// prepareControlSocketPath removes a stale unconnected socket file while
// refusing to unlink non-socket paths or actively listening sockets.
func prepareControlSocketPath(sockPath string) error {
	info, err := os.Lstat(sockPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("stat control socket %s: %w", sockPath, err)
	}
	if info.Mode()&os.ModeSocket == 0 {
		return fmt.Errorf("refusing to remove non-socket path %s", sockPath)
	}
	conn, dialErr := net.DialTimeout("unix", sockPath, 150*time.Millisecond)
	if dialErr == nil {
		_ = conn.Close()
		return fmt.Errorf("control socket %s is already in use", sockPath)
	}
	if err := os.Remove(sockPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing stale control socket %s: %w", sockPath, err)
	}
	return nil
}

type peerCredListener struct {
	net.Listener
	allowedUID uint32
}

func (l *peerCredListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if err := verifyUnixPeerUID(conn, l.allowedUID); err != nil {
			diag.LogWarn("AUTH", "Rejected control socket connection: %v", err)
			_ = conn.Close()
			continue
		}
		return conn, nil
	}
}

func verifyUnixPeerUID(conn net.Conn, allowedUID uint32) error {
	uc, ok := conn.(*net.UnixConn)
	if !ok {
		return errors.New("not a Unix domain socket connection")
	}
	raw, err := uc.SyscallConn()
	if err != nil {
		return fmt.Errorf("syscall conn: %w", err)
	}
	var (
		ucred   *unix.Ucred
		sockErr error
	)
	if err := raw.Control(func(fd uintptr) {
		ucred, sockErr = unix.GetsockoptUcred(int(fd), unix.SOL_SOCKET, unix.SO_PEERCRED)
	}); err != nil {
		return fmt.Errorf("raw control: %w", err)
	}
	if sockErr != nil {
		return fmt.Errorf("SO_PEERCRED: %w", sockErr)
	}
	if ucred.Uid != allowedUID && ucred.Uid != 0 {
		return fmt.Errorf("peer UID %d does not match allowed UID %d", ucred.Uid, allowedUID)
	}
	return nil
}

// startControlServer binds the local Unix control socket when XDG_RUNTIME_DIR
// is available. Failures are non-fatal: local IPC falls back to loopback HTTP.
func startControlServer(server *api.Server) (*http.Server, func()) {
	sockPath := config.ControlSocketPath()
	if sockPath == "" {
		return nil, nil
	}
	ln, cleanup, err := listenControlSocket(sockPath)
	if err != nil {
		diag.LogWarn("SYSTEM", "Control socket disabled (%s): %v", sockPath, err)
		return nil, nil
	}

	ctrlServer := &http.Server{
		Handler:           server.ControlRoutes(),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       60 * time.Second,
		ConnContext: func(ctx context.Context, _ net.Conn) context.Context {
			return api.WithVerifiedLocalPeer(ctx)
		},
	}

	go func() {
		if err := ctrlServer.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			diag.LogWarn("SYSTEM", "Control socket server exited: %v", err)
		}
	}()
	diag.LogInfo("SYSTEM", "Local control socket listening at %s", sockPath)
	return ctrlServer, cleanup
}
