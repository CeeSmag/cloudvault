package main

import (
	"net"
	"os"
	"strings"
)

const (
	sdNotifyReady    = "READY=1"
	sdNotifyStopping = "STOPPING=1"
)

// sdNotify sends a systemd notification datagram (sd_notify(3)) to
// $NOTIFY_SOCKET when running under a Type=notify systemd unit.
// Returns false and does nothing when $NOTIFY_SOCKET is unset or invalid.
func sdNotify(state string) bool {
	sock := strings.TrimSpace(os.Getenv("NOTIFY_SOCKET"))
	if sock == "" || (!strings.HasPrefix(sock, "/") && !strings.HasPrefix(sock, "@")) {
		return false
	}
	conn, err := net.DialUnix("unixgram", nil, &net.UnixAddr{Name: sock, Net: "unixgram"})
	if err != nil {
		return false
	}
	defer func() {
		// Best effort: datagram socket close after write.
		_ = conn.Close()
	}()
	_, err = conn.Write([]byte(state))
	return err == nil
}
