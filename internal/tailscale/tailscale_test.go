package tailscale_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"cloudvault/internal/tailscale"
)

type fakeLoginNode struct {
	mu         sync.Mutex
	state      string
	url        string
	starts     int
	forced     int
	onStart    func(n *fakeLoginNode)
	onForced   func(n *fakeLoginNode)
	afterPolls map[int]func(n *fakeLoginNode)
	polls      int
}

func (n *fakeLoginNode) LoginStatus() (string, string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.polls++
	if f := n.afterPolls[n.polls]; f != nil {
		f(n)
	}
	return n.state, n.url
}

func (n *fakeLoginNode) StartLoginInteractive(ctx context.Context) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.starts++
	if n.onStart != nil {
		n.onStart(n)
	}
	return nil
}

func (n *fakeLoginNode) RestartForceLogin() error {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.forced++
	if n.onForced != nil {
		n.onForced(n)
	}
	return nil
}

func TestRunLoginFlow_FastPath(t *testing.T) {
	node := &fakeLoginNode{
		state: tailscale.StateNeedsLogin,
		url:   "https://login.tailscale.com/a/test",
		afterPolls: map[int]func(n *fakeLoginNode){
			2: func(n *fakeLoginNode) {
				n.state = tailscale.StateRunning
			},
		},
	}

	timings := tailscale.LoginTimings{
		CallTimeout: time.Second,
		URLWait:     time.Second,
		ForcedWait:  time.Second,
		Poll:        10 * time.Millisecond,
	}

	ran := false
	err := tailscale.RunLoginFlow(context.Background(), node, timings, func() error {
		ran = true
		return nil
	})

	if err != nil {
		t.Fatalf("RunLoginFlow error: %v", err)
	}
	if !ran {
		t.Fatalf("Expected onRunning to be called")
	}
	if node.forced != 0 {
		t.Fatalf("Did not expect forced restart, got %d", node.forced)
	}
}

func TestRunLoginFlow_ForcedRestart(t *testing.T) {
	node := &fakeLoginNode{
		state: tailscale.StateStarting,
		onForced: func(n *fakeLoginNode) {
			n.state = tailscale.StateNeedsLogin
			n.url = "https://login.tailscale.com/a/forced"
		},
	}
	node.afterPolls = map[int]func(n *fakeLoginNode){
		10: func(n *fakeLoginNode) {
			if n.forced > 0 {
				n.state = tailscale.StateRunning
			}
		},
	}

	timings := tailscale.LoginTimings{
		CallTimeout: 20 * time.Millisecond,
		URLWait:     20 * time.Millisecond,
		ForcedWait:  200 * time.Millisecond,
		Poll:        5 * time.Millisecond,
	}

	ran := false
	err := tailscale.RunLoginFlow(context.Background(), node, timings, func() error {
		ran = true
		return nil
	})

	if err != nil {
		t.Fatalf("RunLoginFlow error: %v", err)
	}
	if !ran {
		t.Fatalf("Expected onRunning to be called")
	}
	if node.forced != 1 {
		t.Fatalf("Expected 1 forced restart, got %d", node.forced)
	}
}

// Approved after the last look, and before the time was up: that is a login.
func TestRunLoginFlow_ApprovedInTheLastSecond(t *testing.T) {
	approved := map[int]func(*fakeLoginNode){2: func(n *fakeLoginNode) { n.state = tailscale.StateRunning }}
	timings := tailscale.LoginTimings{CallTimeout: time.Second, URLWait: time.Hour, ForcedWait: time.Hour, Poll: time.Hour}
	run := func(ctx context.Context) (saved bool, err error) {
		node := &fakeLoginNode{state: tailscale.StateNeedsLogin, url: "https://login.tailscale.com/a/test", afterPolls: approved}
		err = tailscale.RunLoginFlow(ctx, node, timings, func() error { saved = true; return nil })
		return saved, err
	}
	late, cancel := context.WithTimeout(t.Context(), time.Millisecond)
	defer cancel()
	if saved, err := run(late); !saved || err != nil {
		t.Errorf("saved %v, %v", saved, err)
	}
	replaced, stop := context.WithCancel(t.Context())
	stop()
	if saved, err := run(replaced); saved || err == nil {
		t.Errorf("a login that was replaced: saved %v, %v", saved, err)
	}
}
