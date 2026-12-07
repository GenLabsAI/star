package sessionruntime

// The ownership lease: one row per session, held by exactly one machine at
// a time.
//
// A bundle proves what a tree looked like; it does not confer the right to
// keep writing it. Without a lease, the laptop keeps taking turns after an
// export, the cloud machine takes its own, and the next handoff has to
// choose between two forks of the same session. That is data loss with
// extra steps, so every handoff acquisition, every apply and every reclaim
// checks this row.
//
// The row is mirrored where the far side can see it too: the bundle
// branch carries a `lease` sidecar with (handoff_id, holder, epoch,
// expires_at), and a return bundle must echo the same epoch. A bundle
// cannot rewrite its own ownership because the epoch the sender was given
// is checked against this row, which only the owner of the data directory
// writes.
//
// See docs/design/local-cloud-handoff.md §5.5.

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"
	"time"
)

// Lease errors. Callers match them with errors.Is; the wrapped text says
// who holds the tree and until when, because a refusal has to be
// actionable.
var (
	// ErrLeaseNotFound means the session has never taken a lease.
	ErrLeaseNotFound = errors.New("No handoff lease is recorded for this session")
	// ErrLeaseHeld means a different holder owns the session's tree and
	// the lease has not expired.
	ErrLeaseHeld = errors.New("Another machine holds this session's working tree")
	// ErrLeaseStale means the caller's epoch was superseded by a reclaim,
	// so anything it is about to write describes a tree it no longer owns.
	ErrLeaseStale = errors.New("This handoff's lease epoch was superseded")
	// ErrLeaseExpired means the holder never released and its expiry
	// passed. The recovery path is explicitly reclaiming and re-exporting.
	ErrLeaseExpired = errors.New("This handoff's lease expired")
)

// Lease is the persisted ownership record for one session.
type Lease struct {
	SessionID string
	// Holder names a machine and a process instance ("laptop/3f9a1c"),
	// so a restarted Star cannot resume a lease it did not take.
	Holder string
	// Epoch is monotonic and bumps on every acquisition and every
	// reclaim. A stale writer is fenced by comparing it.
	Epoch int64
	// HandoffID names the bundle this lease was taken for.
	HandoffID string
	// Branch is the published bundle branch, so a restarted process can
	// rebuild the cloud reference without the in-memory pending bundle.
	Branch string
	// Base is the commit the bundle is a delta against.
	Base string
	// IndexTree and WorktreeTree are the outbound tree hashes. The
	// return trip compares them with the local tree to decide between a
	// direct apply and a side worktree.
	IndexTree    string
	WorktreeTree string

	AcquiredAt int64
	ExpiresAt  int64
	ReleasedAt int64
}

// Active reports whether the lease still excludes other holders.
func (l Lease) Active(now time.Time) bool {
	return l.Holder != "" && l.ReleasedAt == 0 && l.ExpiresAt > now.Unix()
}

// CloudHolder is the holder name a published bundle hands ownership to.
// Keeping it a function of the handoff id means the return sidecar can
// echo the exact string without knowing the laptop's process.
func CloudHolder(handoffID string) string {
	return "cloud/" + handoffID
}

// IsCloudHolder reports whether a holder names a cloud machine.
func IsCloudHolder(holder string) bool {
	return strings.HasPrefix(holder, "cloud/")
}

var (
	localHolderOnce sync.Once
	localHolder     string
)

// LocalHolder names this machine and this process instance. It is stable
// for the life of the process and different after a restart, which is what
// makes a forgotten lease expire instead of silently resuming.
func LocalHolder() string {
	localHolderOnce.Do(func() {
		var b [4]byte
		if _, err := rand.Read(b[:]); err != nil {
			localHolder = fmt.Sprintf("%s/%d", MachineLabel(), os.Getpid())
			return
		}
		localHolder = fmt.Sprintf("%s/%s", MachineLabel(), hex.EncodeToString(b[:]))
	})
	return localHolder
}

// LeaseTTL bounds how long a holder may keep the tree without a release.
// It is derived from the payload because a big transfer plus rebuild takes
// longer than a small one: a 25 MiB bundle gets a little over half an hour,
// the 200 MiB cap gets the maximum. The UI shows the expiry while a
// handoff is out.
func LeaseTTL(bundleBytes int64) time.Duration {
	const (
		base    = 15 * time.Minute
		maxTTL  = 60 * time.Minute
		perByte = time.Second / (64 << 10) // one second per 64 KiB
	)
	ttl := base
	if bundleBytes > 0 {
		ttl += time.Duration(bundleBytes) * perByte
	}
	if ttl > maxTTL {
		ttl = maxTTL
	}
	return ttl
}

// LeaseStore reads and writes handoff_lease.
type LeaseStore struct {
	conn *sql.DB
	now  func() time.Time
}

// NewLeaseStore returns a store over the given connection.
func NewLeaseStore(conn *sql.DB) *LeaseStore {
	return &LeaseStore{conn: conn, now: time.Now}
}

// Get reads the session's lease. A session that never handed off has no
// row and yields ErrLeaseNotFound.
func (s *LeaseStore) Get(ctx context.Context, sessionID string) (Lease, error) {
	if s == nil || s.conn == nil || sessionID == "" {
		return Lease{}, ErrLeaseNotFound
	}
	var l Lease
	err := s.conn.QueryRowContext(ctx, `
		SELECT session_id, holder, epoch, handoff_id, branch, base,
		       index_tree, worktree_tree, acquired_at, expires_at, released_at
		FROM handoff_lease
		WHERE session_id = ?`, sessionID,
	).Scan(
		&l.SessionID, &l.Holder, &l.Epoch, &l.HandoffID, &l.Branch, &l.Base,
		&l.IndexTree, &l.WorktreeTree, &l.AcquiredAt, &l.ExpiresAt, &l.ReleasedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return Lease{}, ErrLeaseNotFound
	}
	if err != nil {
		return Lease{}, fmt.Errorf("Failed to read the handoff lease: %w", err)
	}
	return l, nil
}

// Acquire takes the lease for a new export, bumping the epoch. It refuses
// while a different holder is active, which is the refusal that stops a
// second handoff from overwriting work the cloud machine has not handed
// back yet. Re-acquiring as the same holder is a retry and is allowed.
func (s *LeaseStore) Acquire(ctx context.Context, sessionID, holder string, ttl time.Duration) (Lease, error) {
	if s == nil || s.conn == nil {
		return Lease{}, ErrLeaseNotFound
	}
	if sessionID == "" || holder == "" {
		return Lease{}, fmt.Errorf("Failed to take the handoff lease: session and holder are required")
	}
	if ttl <= 0 {
		ttl = LeaseTTL(0)
	}
	now := s.now()
	cur, err := s.Get(ctx, sessionID)
	if err != nil && !errors.Is(err, ErrLeaseNotFound) {
		return Lease{}, err
	}
	if err == nil && cur.Holder != holder {
		if cur.Active(now) {
			return cur, heldError(cur, now)
		}
		// An expired cloud hold is still a claim on the tree. Taking it
		// silently is how two writers end up believing they own the
		// same files; the user has to reclaim it explicitly, which is
		// also what fences the cloud copy's epoch.
		if cur.ReleasedAt == 0 && IsCloudHolder(cur.Holder) {
			return cur, expiredError(cur, now)
		}
	}
	return s.acquireAt(ctx, sessionID, holder, ttl, cur.Epoch)
}

// acquireAt installs epoch+1 only if the row still describes expectEpoch. It
// is a compare-and-swap: two handoffs that raced from the same row cannot
// both install the same new epoch, so only one of them gets to publish.
func (s *LeaseStore) acquireAt(ctx context.Context, sessionID, holder string, ttl time.Duration, expectEpoch int64) (Lease, error) {
	now := s.now()
	epoch := expectEpoch + 1
	res, err := s.conn.ExecContext(ctx, `
		INSERT INTO handoff_lease
			(session_id, holder, epoch, handoff_id, branch, base,
			 index_tree, worktree_tree, acquired_at, expires_at, released_at)
		VALUES (?, ?, ?, '', '', '', '', '', ?, ?, 0)
		ON CONFLICT(session_id) DO UPDATE SET
			holder = excluded.holder,
			epoch = excluded.epoch,
			handoff_id = '',
			branch = '',
			base = '',
			index_tree = '',
			worktree_tree = '',
			acquired_at = excluded.acquired_at,
			expires_at = excluded.expires_at,
			released_at = 0
		WHERE handoff_lease.epoch = ?`,
		sessionID, holder, epoch, now.Unix(), now.Add(ttl).Unix(), expectEpoch,
	)
	if err != nil {
		return Lease{}, fmt.Errorf("Failed to take the handoff lease: %w", err)
	}
	if n, rerr := res.RowsAffected(); rerr == nil && n == 0 {
		return Lease{}, fmt.Errorf("%w: another handoff took the lease first; try again", ErrLeaseStale)
	}
	return s.Get(ctx, sessionID)
}

// Handoff describes what a lease is being transferred for.
type Handoff struct {
	HandoffID    string
	Branch       string
	Base         string
	IndexTree    string
	WorktreeTree string
}

// Transfer hands the lease to another holder at the same epoch. The
// destination of a handoff takes ownership this way so nothing the origin
// already sent becomes stale; a new acquisition would bump the epoch and
// invalidate the bundle in flight.
func (s *LeaseStore) Transfer(ctx context.Context, sessionID, holder string, expectEpoch int64, ttl time.Duration, h Handoff) (Lease, error) {
	if s == nil || s.conn == nil {
		return Lease{}, ErrLeaseNotFound
	}
	cur, err := s.Get(ctx, sessionID)
	if err != nil {
		return Lease{}, err
	}
	now := s.now()
	if !cur.Active(now) {
		return cur, expiredError(cur, now)
	}
	if cur.Epoch != expectEpoch {
		return cur, staleError(cur, expectEpoch)
	}
	if ttl <= 0 {
		ttl = LeaseTTL(0)
	}
	_, err = s.conn.ExecContext(ctx, `
		UPDATE handoff_lease
		SET holder = ?, handoff_id = ?, branch = ?, base = ?,
		    index_tree = ?, worktree_tree = ?, expires_at = ?, released_at = 0
		WHERE session_id = ? AND epoch = ?`,
		holder, h.HandoffID, h.Branch, h.Base, h.IndexTree, h.WorktreeTree,
		now.Add(ttl).Unix(), sessionID, expectEpoch,
	)
	if err != nil {
		return Lease{}, fmt.Errorf("Failed to transfer the handoff lease: %w", err)
	}
	return s.Get(ctx, sessionID)
}

// Renew extends the current holder's expiry, used when a slow transfer is
// still making progress. It refuses a superseded epoch.
func (s *LeaseStore) Renew(ctx context.Context, sessionID, holder string, expectEpoch int64, ttl time.Duration) (Lease, error) {
	cur, err := s.Get(ctx, sessionID)
	if err != nil {
		return Lease{}, err
	}
	now := s.now()
	if cur.Epoch != expectEpoch {
		return cur, staleError(cur, expectEpoch)
	}
	if cur.Holder != holder {
		return cur, heldError(cur, now)
	}
	if ttl <= 0 {
		ttl = LeaseTTL(0)
	}
	if _, err := s.conn.ExecContext(ctx,
		`UPDATE handoff_lease SET expires_at = ? WHERE session_id = ? AND epoch = ?`,
		now.Add(ttl).Unix(), sessionID, expectEpoch,
	); err != nil {
		return Lease{}, fmt.Errorf("Failed to renew the handoff lease: %w", err)
	}
	return s.Get(ctx, sessionID)
}

// Reclaim takes the tree back on this machine and bumps the epoch, which
// invalidates any bundle already in flight: the far side's copy now names
// a superseded epoch and its apply is refused. This is the honest
// alternative to letting a local edit become a silent second writer.
func (s *LeaseStore) Reclaim(ctx context.Context, sessionID, holder string) (Lease, error) {
	if s == nil || s.conn == nil {
		return Lease{}, ErrLeaseNotFound
	}
	cur, err := s.Get(ctx, sessionID)
	if err != nil && !errors.Is(err, ErrLeaseNotFound) {
		return Lease{}, err
	}
	now := s.now()
	epoch := cur.Epoch + 1
	_, err = s.conn.ExecContext(ctx, `
		INSERT INTO handoff_lease
			(session_id, holder, epoch, handoff_id, branch, base,
			 index_tree, worktree_tree, acquired_at, expires_at, released_at)
		VALUES (?, ?, ?, '', '', '', '', '', ?, ?, ?)
		ON CONFLICT(session_id) DO UPDATE SET
			holder = excluded.holder,
			epoch = excluded.epoch,
			handoff_id = '',
			branch = '',
			base = '',
			index_tree = '',
			worktree_tree = '',
			acquired_at = excluded.acquired_at,
			expires_at = excluded.expires_at,
			released_at = excluded.released_at`,
		sessionID, holder, epoch, now.Unix(), now.Unix(), now.Unix(),
	)
	if err != nil {
		return Lease{}, fmt.Errorf("Failed to reclaim the working tree: %w", err)
	}
	return s.Get(ctx, sessionID)
}

// Release ends the lease, but only for the holder and epoch that own it.
func (s *LeaseStore) Release(ctx context.Context, sessionID, holder string, expectEpoch int64) error {
	if s == nil || s.conn == nil {
		return nil
	}
	if _, err := s.conn.ExecContext(ctx,
		`UPDATE handoff_lease SET released_at = ?
		 WHERE session_id = ? AND holder = ? AND epoch = ?`,
		s.now().Unix(), sessionID, holder, expectEpoch,
	); err != nil {
		return fmt.Errorf("Failed to release the handoff lease: %w", err)
	}
	return nil
}

// Delete forgets a session's lease when the session itself is deleted.
func (s *LeaseStore) Delete(ctx context.Context, sessionID string) error {
	if s == nil || s.conn == nil || sessionID == "" {
		return nil
	}
	if _, err := s.conn.ExecContext(ctx, `DELETE FROM handoff_lease WHERE session_id = ?`, sessionID); err != nil {
		return fmt.Errorf("Failed to delete the handoff lease: %w", err)
	}
	return nil
}

func heldError(l Lease, now time.Time) error {
	until := time.Unix(l.ExpiresAt, 0).Format(time.RFC3339)
	left := time.Duration(0)
	if l.ExpiresAt > now.Unix() {
		left = (time.Duration(l.ExpiresAt-now.Unix()) * time.Second).Round(time.Second)
	}
	return fmt.Errorf("%w: held by %s until %s (in %s); bring it back or reclaim it first",
		ErrLeaseHeld, l.Holder, until, left)
}

func staleError(l Lease, got int64) error {
	return fmt.Errorf("%w: the bundle was taken at epoch %d, the session is at epoch %d; wake the cloud machine once so it snapshots this hold, or reclaim the tree",
		ErrLeaseStale, got, l.Epoch)
}

func expiredError(l Lease, now time.Time) error {
	return fmt.Errorf("%w: holder %s never released it (expired %s); reclaim and re-export",
		ErrLeaseExpired, l.Holder, time.Unix(l.ExpiresAt, 0).Format(time.RFC3339))
}
