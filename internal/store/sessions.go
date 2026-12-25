package store

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/reynboo/nodos/internal/crypto"
)

// Session is one signed-in browser. The bearer token carries its ID, so revoking the row signs that browser out.
type Session struct {
	ID         string    `json:"id"`
	UserID     string    `json:"user_id"`
	IPAddr     string    `json:"ip_addr"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

// ErrSessionInvalid means the session was revoked, expired, or its user no longer exists.
var ErrSessionInvalid = errors.New("session revoked or expired")

const sessionDDL = `
CREATE TABLE IF NOT EXISTS sessions (
	id TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	ip_addr TEXT NOT NULL DEFAULT '',
	user_agent TEXT NOT NULL DEFAULT '',
	created_at INTEGER NOT NULL,
	last_seen_at INTEGER NOT NULL,
	expires_at INTEGER NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
CREATE INDEX IF NOT EXISTS idx_sessions_user ON sessions(user_id, last_seen_at DESC);

CREATE TABLE IF NOT EXISTS recovery_codes (
	code_hash TEXT PRIMARY KEY,
	user_id TEXT NOT NULL,
	created_at INTEGER NOT NULL,
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS known_login_ips (
	user_id TEXT NOT NULL,
	ip_addr TEXT NOT NULL,
	first_seen_at INTEGER NOT NULL,
	PRIMARY KEY(user_id, ip_addr),
	FOREIGN KEY(user_id) REFERENCES users(id) ON DELETE CASCADE
);
`

// CreateUser adds an account. The password must already be hashed.
func (s *Store) CreateUser(ctx context.Context, u User) error {
	if u.ID == "" {
		u.ID = uuid.NewString()
	}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO users (id, email, name, password_hash, role, created_at) VALUES (?, ?, ?, ?, ?, ?)`,
		u.ID, strings.ToLower(strings.TrimSpace(u.Email)), u.Name, u.PasswordHash, u.Role, time.Now().UTC())
	return err
}

// CreateSession records a new signed-in browser.
func (s *Store) CreateSession(ctx context.Context, userID, ip, userAgent string, ttl time.Duration) (*Session, error) {
	if len(userAgent) > 300 {
		userAgent = userAgent[:300]
	}
	now := time.Now().UTC().Truncate(time.Second)
	se := &Session{ID: uuid.NewString(), UserID: userID, IPAddr: ip, UserAgent: userAgent, CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(ttl)}
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO sessions (id, user_id, ip_addr, user_agent, created_at, last_seen_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		se.ID, se.UserID, se.IPAddr, se.UserAgent, now.Unix(), now.Unix(), se.ExpiresAt.Unix(),
	)
	if err != nil {
		return nil, err
	}
	return se, nil
}

// SessionUser returns the current account behind a live session. The role comes from the database,
// so a role change or account removal applies to the next request instead of the next login.
func (s *Store) SessionUser(ctx context.Context, sessionID, userID string) (*User, error) {
	var u User
	var totpEn int
	var lastSeen int64
	now := time.Now().Unix()
	err := s.db.QueryRowContext(ctx,
		`SELECT u.id, u.email, u.name, u.role, u.totp_enabled, s.last_seen_at
		 FROM sessions s JOIN users u ON u.id = s.user_id
		 WHERE s.id = ? AND s.user_id = ? AND s.expires_at > ?`,
		sessionID, userID, now,
	).Scan(&u.ID, &u.Email, &u.Name, &u.Role, &totpEn, &lastSeen)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrSessionInvalid
	}
	if err != nil {
		return nil, err
	}
	u.TOTPEnabled = totpEn == 1
	if now-lastSeen >= 60 {
		_, _ = s.db.ExecContext(ctx, `UPDATE sessions SET last_seen_at = ? WHERE id = ?`, now, sessionID)
	}
	return &u, nil
}

// ListSessions returns a user's live sessions, most recently used first.
func (s *Store) ListSessions(ctx context.Context, userID string) ([]Session, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT id, user_id, ip_addr, user_agent, created_at, last_seen_at, expires_at FROM sessions
		 WHERE user_id = ? AND expires_at > ? ORDER BY last_seen_at DESC`,
		userID, time.Now().Unix(),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]Session, 0)
	for rows.Next() {
		var se Session
		var created, seen, exp int64
		if err := rows.Scan(&se.ID, &se.UserID, &se.IPAddr, &se.UserAgent, &created, &seen, &exp); err != nil {
			return nil, err
		}
		se.CreatedAt, se.LastSeenAt, se.ExpiresAt = time.Unix(created, 0).UTC(), time.Unix(seen, 0).UTC(), time.Unix(exp, 0).UTC()
		out = append(out, se)
	}
	return out, rows.Err()
}

// RevokeSession signs one browser out. It reports whether a session of that user was removed.
func (s *Store) RevokeSession(ctx context.Context, userID, sessionID string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE id = ? AND user_id = ?`, sessionID, userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// RevokeOtherSessions signs out every browser of a user except keepID.
func (s *Store) RevokeOtherSessions(ctx context.Context, userID, keepID string) (int64, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM sessions WHERE user_id = ? AND id != ?`, userID, keepID)
	if err != nil {
		return 0, err
	}
	return res.RowsAffected()
}

// RememberLoginIP stores the address of a successful login. isNew is true only when the user has
// signed in before, but never from this address (the very first login is not suspicious).
func (s *Store) RememberLoginIP(ctx context.Context, userID, ip string) (isNew bool, err error) {
	var known, same int
	if err := s.db.QueryRowContext(ctx,
		`SELECT COUNT(*), COALESCE(SUM(ip_addr = ?), 0) FROM known_login_ips WHERE user_id = ?`, ip, userID,
	).Scan(&known, &same); err != nil {
		return false, err
	}
	if same > 0 {
		return false, nil
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT OR IGNORE INTO known_login_ips (user_id, ip_addr, first_seen_at) VALUES (?, ?, ?)`, userID, ip, time.Now().Unix())
	return known > 0, err
}

// ClaimTOTPStep marks a time step as used. It returns false when this step or a later one was already
// used, which stops a code that was seen over someone's shoulder from working twice.
func (s *Store) ClaimTOTPStep(ctx context.Context, userID string, step int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `UPDATE users SET totp_last_step = ? WHERE id = ? AND totp_last_step < ?`, step, userID, step)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ReplaceRecoveryCodes stores hashes of a fresh set of one-time codes and drops the old set.
func (s *Store) ReplaceRecoveryCodes(ctx context.Context, userID string, codes []string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(ctx, `DELETE FROM recovery_codes WHERE user_id = ?`, userID); err != nil {
		return err
	}
	now := time.Now().Unix()
	for _, c := range codes {
		if _, err := tx.ExecContext(ctx, `INSERT INTO recovery_codes (code_hash, user_id, created_at) VALUES (?, ?, ?)`, crypto.HashToken(userID+":"+c), userID, now); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// UseRecoveryCode consumes a one-time code and reports whether it was valid.
func (s *Store) UseRecoveryCode(ctx context.Context, userID, code string) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM recovery_codes WHERE code_hash = ? AND user_id = ?`, crypto.HashToken(userID+":"+code), userID)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// CountRecoveryCodes returns how many unused codes a user has left.
func (s *Store) CountRecoveryCodes(ctx context.Context, userID string) (int, error) {
	var n int
	err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM recovery_codes WHERE user_id = ?`, userID).Scan(&n)
	return n, err
}
