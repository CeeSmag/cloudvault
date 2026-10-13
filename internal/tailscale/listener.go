package tailscale

import (
	"net"
	"time"
)

type keepAliveListener struct {
	net.Listener
	keepAlivePeriod time.Duration
}

// NewKeepAliveListener wraps a net.Listener to ensure TCP keep-alive probes are sent periodically.
func NewKeepAliveListener(ln net.Listener, d time.Duration) net.Listener {
	if ln == nil {
		return nil
	}
	return &keepAliveListener{
		Listener:        ln,
		keepAlivePeriod: d,
	}
}

func (l *keepAliveListener) Accept() (net.Conn, error) {
	conn, err := l.Listener.Accept()
	if err != nil {
		return nil, err
	}
	if tc, ok := conn.(*net.TCPConn); ok {
		_ = tc.SetKeepAlive(true)
		_ = tc.SetKeepAlivePeriod(l.keepAlivePeriod)
	} else if kc, ok := conn.(interface {
		SetKeepAlive(bool) error
		SetKeepAlivePeriod(time.Duration) error
	}); ok {
		_ = kc.SetKeepAlive(true)
		_ = kc.SetKeepAlivePeriod(l.keepAlivePeriod)
	}
	return conn, nil
}
