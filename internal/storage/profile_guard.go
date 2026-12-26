package storage

import (
	"context"
	"database/sql"
	"errors"
)

type ProfileGuardConfig struct {
	CheckName     bool
	CheckUsername bool
	CheckBio      bool
	CheckAvatar   bool
	Action        string // "warn_mute", "kick", "ban", "strict_captcha"
}

var profileGuardSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_profile_guard (
		group_id BIGINT PRIMARY KEY,
		check_name BOOLEAN NOT NULL DEFAULT TRUE,
		check_username BOOLEAN NOT NULL DEFAULT TRUE,
		check_bio BOOLEAN NOT NULL DEFAULT TRUE,
		check_avatar BOOLEAN NOT NULL DEFAULT FALSE,
		action ENUM('warn_mute','kick','ban','strict_captcha') NOT NULL DEFAULT 'strict_captcha'
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func DefaultProfileGuardConfig() ProfileGuardConfig {
	return ProfileGuardConfig{
		CheckName:     true,
		CheckUsername: true,
		CheckBio:      true,
		CheckAvatar:   false,
		Action:        "strict_captcha",
	}
}

func validProfileAction(a string) bool {
	return a == "warn_mute" || a == "kick" || a == "ban" || a == "strict_captcha"
}

func (m MySQL) ProfileGuardConfig(ctx context.Context, group int64) (ProfileGuardConfig, error) {
	c := DefaultProfileGuardConfig()
	err := m.DB.QueryRowContext(ctx, `SELECT check_name, check_username, check_bio, check_avatar, action
		FROM group_profile_guard WHERE group_id=?`, group).
		Scan(&c.CheckName, &c.CheckUsername, &c.CheckBio, &c.CheckAvatar, &c.Action)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		return c, nil
	}
	if !validProfileAction(c.Action) {
		c.Action = "strict_captcha"
	}
	return c, err
}

func (m MySQL) SaveProfileGuardConfig(ctx context.Context, group int64, c ProfileGuardConfig) error {
	if !validProfileAction(c.Action) {
		c.Action = "strict_captcha"
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_profile_guard
		(group_id, check_name, check_username, check_bio, check_avatar, action)
		VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		check_name=VALUES(check_name), check_username=VALUES(check_username),
		check_bio=VALUES(check_bio), check_avatar=VALUES(check_avatar), action=VALUES(action)`,
		group, c.CheckName, c.CheckUsername, c.CheckBio, c.CheckAvatar, c.Action)
	return err
}
