package threads

// Local runs join the account, but only the laptop that started one may
// control it (GenLabsAI/star#52). The laptop keeps one device id, registers
// each local run with it, and sends it as X-Star-Device-Id on control calls
// and heartbeats. The id is a plain label, never a secret.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const deviceIDFileName = "device_id"

// newDeviceID makes a random device id for this machine.
func newDeviceID() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return fmt.Sprintf("device-%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

// DeviceID returns the stable id this machine uses to register its local
// runs. The id is made once and kept in the data directory.
func (r *Recorder) DeviceID() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.deviceID != "" {
		return r.deviceID
	}
	if r.dataDir != "" {
		r.deviceID = EnsureDeviceID(filepath.Join(r.dataDir, indexDirName))
		return r.deviceID
	}
	r.deviceID = newDeviceID()
	return r.deviceID
}

// EnsureDeviceID returns the stable device id kept in the threads data
// folder, creating the file when it is missing. The Watchtower command and
// Star Desktop's daemon read the same file, so seen points and unread
// counts use one device id per machine.
func EnsureDeviceID(threadsDir string) string {
	if strings.TrimSpace(threadsDir) == "" {
		return newDeviceID()
	}
	path := filepath.Join(threadsDir, deviceIDFileName)
	if data, err := os.ReadFile(path); err == nil {
		if id := strings.TrimSpace(string(data)); id != "" {
			return id
		}
	}
	id := newDeviceID()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		slog.Warn("Failed to create the device id folder", "error", err)
		return id
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(id+"\n"), 0o644); err != nil {
		slog.Warn("Failed to save the device id", "error", err)
		return id
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		slog.Warn("Failed to save the device id", "error", err)
	}
	return id
}

// LocalThreadDeviceID returns this machine's device id when threadID is a
// local thread this machine owns, and empty otherwise. It is used when
// control goes through the account's hub routes.
func (r *Recorder) LocalThreadDeviceID(threadID string) string {
	if threadID == "" {
		return ""
	}
	r.mu.Lock()
	sessions := make(map[string]*sessionThread, len(r.sessions))
	for id, st := range r.sessions {
		sessions[id] = st
	}
	dataDir := r.dataDir
	r.mu.Unlock()
	for _, st := range sessions {
		st.mu.Lock()
		idMatches := st.threadID == threadID
		source := st.source
		st.mu.Unlock()
		if idMatches && source != "cloud" {
			return r.DeviceID()
		}
	}
	if dataDir == "" {
		return ""
	}
	dir := filepath.Join(dataDir, indexDirName)
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			continue
		}
		var stored index
		if json.Unmarshal(data, &stored) != nil || stored.ThreadID != threadID {
			continue
		}
		if stored.Source == "" || stored.Source == "local" {
			return r.DeviceID()
		}
	}
	return ""
}

// leaseSeconds is the lease length sent on register and heartbeat.
func (r *Recorder) leaseSeconds() int {
	r.mu.Lock()
	ttl := r.leaseTTL
	r.mu.Unlock()
	if ttl <= 0 {
		ttl = DefaultLeaseTTL
	}
	seconds := int(ttl / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return seconds
}

// startLocalHeartbeat renews a local run's lease until stopHeartbeat is
// called. A failed heartbeat is logged; the local turn keeps running.
func (r *Recorder) startLocalHeartbeat(run *activeRun, client *Client) {
	if run == nil || client == nil {
		return
	}
	r.mu.Lock()
	interval := r.heartbeatInterval
	r.mu.Unlock()
	if interval <= 0 {
		interval = DefaultHeartbeatInterval
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	run.heartbeatCancel = cancel
	run.heartbeatDone = done
	runID := run.id
	seconds := r.leaseSeconds()
	go func() {
		defer close(done)
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				callCtx, callCancel := context.WithTimeout(ctx, 5*time.Second)
				err := client.HeartbeatRun(callCtx, runID, seconds)
				callCancel()
				if err != nil && ctx.Err() == nil {
					slog.Warn("Local run heartbeat failed", "run", runID, "error", err)
				}
			}
		}
	}()
}

// stopLocalHeartbeat stops the heartbeat loop and waits for it to exit.
func (r *Recorder) stopLocalHeartbeat(run *activeRun) {
	if run == nil {
		return
	}
	cancel := run.heartbeatCancel
	done := run.heartbeatDone
	run.heartbeatCancel = nil
	run.heartbeatDone = nil
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}
