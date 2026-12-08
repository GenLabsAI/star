package cloud

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
)

// errStreamClosed reports a stream whose socket is gone but whose turn
// context is still alive, the case a reconnect is meant to handle.
var errStreamClosed = errors.New("relay stream closed")

// keepaliveInterval is how often the browser direction pings the relay. The
// relay drops a direction that goes quiet (see the _pump idle handling
// server-side), so this must stay short.
const keepaliveInterval = 500 * time.Millisecond

// keepaliveDeadAfter is how long keepalives may fail before the connection
// counts as dead. A socket that vanished without a close frame only surfaces
// here, so a wait that trusts the relay must consult it.
var keepaliveDeadAfter = 6 * time.Second

// relayStream is one connection to the cloud relay plus the goroutines
// that frame it. A turn builds a fresh one after every drop; the bridge
// keeps the turn running and replays the frames the viewer missed, so a
// new connection resumes rather than restarts.
type relayStream struct {
	ctx  context.Context
	conn *websocket.Conn

	mu        sync.Mutex
	frames    chan rpcMsg
	errs      chan error
	done      chan struct{}
	closeOnce sync.Once

	// lastKeepalive is when the socket last accepted a keepalive write, in
	// unix nanoseconds. It is what tells a quiet relay from a dead one.
	lastKeepalive atomic.Int64
	// dead is set once the reader hits a socket error. The error itself
	// travels through errs so a waiter can report why.
	dead atomic.Bool
}

func newRelayStream(ctx context.Context, conn *websocket.Conn) *relayStream {
	s := &relayStream{
		ctx:    ctx,
		conn:   conn,
		frames: make(chan rpcMsg),
		errs:   make(chan error, 1),
		done:   make(chan struct{}),
	}
	s.lastKeepalive.Store(time.Now().UnixNano())
	conn.SetReadLimit(relayReadLimit)
	go s.readLoop()
	go s.pingLoop()
	return s
}

// readLoop decodes frames until the socket fails or the runner exits. It
// is the only reader: concurrent reads on one websocket are illegal.
func (s *relayStream) readLoop() {
	for {
		// Read with a lifetime independent of the turn: canceling the turn
		// must not tear the socket down before the pause frames are sent.
		_, data, err := s.conn.Read(context.Background())
		if err != nil {
			s.fail(err)
			return
		}
		if len(data) == 0 {
			continue
		}
		// PTY-style framing like the harness runner uses: 0x00 is data,
		// 0x02 is the runner exiting.
		if data[0] == 0x02 {
			s.deliver(rpcMsg{JSONRPC: "2.0", Method: "exit"})
			return
		}
		if data[0] <= 0x03 {
			data = data[1:]
		}
		if len(data) == 0 {
			continue
		}
		var msg rpcMsg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		s.deliver(msg)
	}
}

func (s *relayStream) deliver(msg rpcMsg) {
	select {
	case s.frames <- msg:
	case <-s.done:
	case <-s.ctx.Done():
	}
}

func (s *relayStream) fail(err error) {
	s.dead.Store(true)
	select {
	case s.errs <- err:
	default:
	}
}

// pingLoop keeps the relay's browser direction from timing out while the
// model thinks. It stops with the stream. A keepalive the socket accepts is
// also the only proof the connection still carries bytes, which is what alive
// reads.
func (s *relayStream) pingLoop() {
	t := time.NewTicker(keepaliveInterval)
	defer t.Stop()
	for {
		select {
		case <-s.done:
			return
		case <-s.ctx.Done():
			return
		case <-t.C:
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			s.mu.Lock()
			err := s.conn.Write(ctx, websocket.MessageBinary, []byte{0x03})
			s.mu.Unlock()
			cancel()
			if err == nil {
				s.lastKeepalive.Store(time.Now().UnixNano())
			}
		}
	}
}

// alive reports why the relay connection can no longer carry the turn, or nil
// while it is healthy. A relay that is merely quiet — a cold runner that has
// not attached yet — is alive: keepalives still land and the reader has not
// failed. Only a failed socket, or keepalives that stopped landing, count as
// death, which is what lets a wait for a runner last as long as the
// connection does instead of expiring on a clock.
func (s *relayStream) alive() error {
	if s.dead.Load() {
		return errors.New("the relay connection failed")
	}
	quiet := time.Since(time.Unix(0, s.lastKeepalive.Load()))
	if quiet > keepaliveDeadAfter {
		return fmt.Errorf("the relay stopped accepting keepalives %s ago", quiet.Round(time.Second))
	}
	return nil
}

// next returns the next frame, an error, or errRunnerNotReady when the
// optional timeout elapses. A negative timeout waits forever.
func (s *relayStream) next(timeout time.Duration) (rpcMsg, error) {
	var timeoutCh <-chan time.Time
	if timeout >= 0 {
		t := time.NewTimer(timeout)
		defer t.Stop()
		timeoutCh = t.C
	}
	select {
	case msg := <-s.frames:
		return msg, nil
	case err := <-s.errs:
		return rpcMsg{}, err
	case <-timeoutCh:
		return rpcMsg{}, errRunnerNotReady
	case <-s.ctx.Done():
		return rpcMsg{}, s.ctx.Err()
	case <-s.done:
		return rpcMsg{}, errStreamClosed
	}
}

func (s *relayStream) write(v any) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(s.ctx, 10*time.Second)
	defer cancel()
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conn.Write(ctx, websocket.MessageText, data)
}

// pauseRemote asks the runner to stop the turn and wind down. It uses a
// fresh deadline because the turn context is already canceled by the time
// the user pauses.
func (s *relayStream) pauseRemote(sessionID string) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	frames := []any{
		map[string]any{
			"jsonrpc": "2.0", "method": "session/cancel",
			"params": map[string]any{"sessionId": sessionID},
		},
		map[string]any{"type": "acp_pause"},
	}
	for _, frame := range frames {
		data, err := json.Marshal(frame)
		if err != nil {
			continue
		}
		s.mu.Lock()
		werr := s.conn.Write(ctx, websocket.MessageText, data)
		s.mu.Unlock()
		slog.Info("Cloud pause frame sent", "error", werr)
	}
}

func (s *relayStream) close() {
	s.closeOnce.Do(func() {
		close(s.done)
		_ = s.conn.Close(websocket.StatusNormalClosure, "reconnect")
	})
}

// nextBackoff grows the reconnect wait without ever stalling for long.
func nextBackoff(d time.Duration) time.Duration {
	d *= 2
	// A sleeping user must not lose a turn to a short outage, so the cap
	// is generous: retries continue until the turn is canceled.
	if d > 30*time.Second {
		return 30 * time.Second
	}
	return d
}

// sleepCtx waits, returning false when the turn is canceled first.
func sleepCtx(ctx context.Context, d time.Duration) bool {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-ctx.Done():
		return false
	}
}
