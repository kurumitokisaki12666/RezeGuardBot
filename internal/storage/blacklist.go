package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type BlacklistPolicy struct {
	CASEnabled   bool
	LOLSEnabled  bool
	GKYEnabled   bool
	MediumAction string // "strict_captcha" or "log_only"
}

type BlacklistWhitelistEntry struct {
	ID         int64
	GroupID    int64 // 0 means global
	UserID     int64
	Reason     string
	OperatorID int64
	ExpiresAt  int64 // 0 means permanent
	CreatedAt  int64
}

var blacklistSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_blacklist_policy (
		group_id BIGINT PRIMARY KEY,
		cas_enabled BOOLEAN NOT NULL DEFAULT FALSE,
		lols_enabled BOOLEAN NOT NULL DEFAULT TRUE,
		gky_enabled BOOLEAN NOT NULL DEFAULT FALSE,
		medium_action ENUM('strict_captcha','log_only') NOT NULL DEFAULT 'strict_captcha',
		updated_at BIGINT NOT NULL DEFAULT 0
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS blacklist_whitelist (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		group_id BIGINT NOT NULL DEFAULT 0,
		user_id BIGINT NOT NULL,
		reason VARCHAR(300) NOT NULL DEFAULT '',
		operator_id BIGINT NOT NULL DEFAULT 0,
		expires_at BIGINT NOT NULL DEFAULT 0,
		created_at BIGINT NOT NULL DEFAULT 0,
		UNIQUE KEY uk_bl_wl(group_id, user_id),
		KEY idx_bl_wl_user(user_id, expires_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func defaultBlacklistPolicy() BlacklistPolicy {
	return BlacklistPolicy{
		CASEnabled:   false,
		LOLSEnabled:  true,
		GKYEnabled:   false,
		MediumAction: "strict_captcha",
	}
}

func (m MySQL) BlacklistPolicy(ctx context.Context, group int64) (BlacklistPolicy, error) {
	p := defaultBlacklistPolicy()
	err := m.DB.QueryRowContext(ctx, `SELECT cas_enabled, lols_enabled, gky_enabled, medium_action
		FROM group_blacklist_policy WHERE group_id=?`, group).
		Scan(&p.CASEnabled, &p.LOLSEnabled, &p.GKYEnabled, &p.MediumAction)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		// Backward-compatibility: inherit legacy groupinfo.casCheckFlag when no row exists yet.
		var casFlag string
		legErr := m.DB.QueryRowContext(ctx, "SELECT COALESCE(casCheckFlag,'close') FROM groupinfo WHERE groupId=? LIMIT 1", groupKey(group)).Scan(&casFlag)
		if legErr == nil && casFlag == "open" {
			p.CASEnabled = true
		}
		return p, nil
	}
	if p.MediumAction != "strict_captcha" && p.MediumAction != "log_only" {
		p.MediumAction = "strict_captcha"
	}
	return p, err
}

func (m MySQL) SetBlacklistPolicy(ctx context.Context, group int64, p BlacklistPolicy) error {
	if p.MediumAction != "strict_captcha" && p.MediumAction != "log_only" {
		p.MediumAction = "strict_captcha"
	}
	now := time.Now().Unix()
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_blacklist_policy
		(group_id, cas_enabled, lols_enabled, gky_enabled, medium_action, updated_at)
		VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		cas_enabled=VALUES(cas_enabled), lols_enabled=VALUES(lols_enabled),
		gky_enabled=VALUES(gky_enabled), medium_action=VALUES(medium_action),
		updated_at=VALUES(updated_at)`,
		group, p.CASEnabled, p.LOLSEnabled, p.GKYEnabled, p.MediumAction, now)
	return err
}

func (m MySQL) IsBlacklistedWhitelisted(ctx context.Context, group, user int64) (bool, error) {
	now := time.Now().Unix()
	var yes bool
	err := m.DB.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM blacklist_whitelist
		WHERE (group_id=0 OR group_id=?) AND user_id=? AND (expires_at=0 OR expires_at>?)
	)`, group, user, now).Scan(&yes)
	if optional(err) {
		return false, nil
	}
	return yes, err
}

func (m MySQL) AddBlacklistWhitelist(ctx context.Context, e BlacklistWhitelistEntry) error {
	now := e.CreatedAt
	if now == 0 {
		now = time.Now().Unix()
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO blacklist_whitelist
		(group_id, user_id, reason, operator_id, expires_at, created_at)
		VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		reason=VALUES(reason), operator_id=VALUES(operator_id),
		expires_at=VALUES(expires_at), created_at=VALUES(created_at)`,
		e.GroupID, e.UserID, clip(e.Reason, 300), e.OperatorID, e.ExpiresAt, now)
	return err
}
