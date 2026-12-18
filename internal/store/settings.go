package store

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// GetSetting returns a stored setting value and whether it exists.
func (s *Store) GetSetting(ctx context.Context, key string) (string, bool, error) {
	var v string
	err := s.db.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, key).Scan(&v)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return v, true, nil
}

// SetSetting inserts or replaces a setting value.
func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.db.ExecContext(ctx,
		`INSERT INTO settings (key, value, updated_at) VALUES (?, ?, ?)
		 ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = excluded.updated_at`,
		key, value, time.Now().UTC(),
	)
	return err
}

// DeleteSetting removes a setting so its default applies again.
func (s *Store) DeleteSetting(ctx context.Context, key string) error {
	_, err := s.db.ExecContext(ctx, `DELETE FROM settings WHERE key = ?`, key)
	return err
}

// SettingString returns the stored value or fallback when unset or unreadable.
func (s *Store) SettingString(ctx context.Context, key, fallback string) string {
	v, ok, err := s.GetSetting(ctx, key)
	if err != nil || !ok {
		return fallback
	}
	return v
}

// SettingInt returns the stored integer or fallback when unset or invalid.
func (s *Store) SettingInt(ctx context.Context, key string, fallback int) int {
	v, ok, err := s.GetSetting(ctx, key)
	if err != nil || !ok {
		return fallback
	}
	n, err := strconv.Atoi(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return n
}

// SettingBool returns the stored boolean or fallback when unset or invalid.
func (s *Store) SettingBool(ctx context.Context, key string, fallback bool) bool {
	v, ok, err := s.GetSetting(ctx, key)
	if err != nil || !ok {
		return fallback
	}
	b, err := strconv.ParseBool(strings.TrimSpace(v))
	if err != nil {
		return fallback
	}
	return b
}
