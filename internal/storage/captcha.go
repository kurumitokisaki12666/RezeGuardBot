package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const (
	ModeDynamicGrid = "dynamic_grid"
	ModeManualVerify = "manualVerify"
)

type CaptchaConfig struct {
	TimeoutGroupSec   int
	TimeoutPrivateSec int
	MaxAttempts       int
	MinClickMs        int
	BudgetLimit       int
}

type VerifyBudget struct {
	GroupID       int64
	UserID        int64
	FailCount     int
	WindowStart   int64
	CooldownUntil int64
}

var captchaSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_captcha_config (
		group_id BIGINT PRIMARY KEY,
		timeout_group_sec INT NOT NULL DEFAULT 120,
		timeout_private_sec INT NOT NULL DEFAULT 180,
		max_attempts INT NOT NULL DEFAULT 2,
		min_click_ms INT NOT NULL DEFAULT 600,
		budget_limit INT NOT NULL DEFAULT 6
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS verify_budget (
		group_id BIGINT NOT NULL,
		user_id BIGINT NOT NULL,
		fail_count INT NOT NULL DEFAULT 0,
		window_start BIGINT NOT NULL DEFAULT 0,
		cooldown_until BIGINT NOT NULL DEFAULT 0,
		PRIMARY KEY(group_id, user_id),
		KEY idx_vb_cooldown(cooldown_until)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS reze_migration_backup_v032 (
		group_id VARCHAR(50) PRIMARY KEY,
		old_captcha_mode VARCHAR(50) NOT NULL,
		backed_up_at BIGINT NOT NULL
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func DefaultCaptchaConfig() CaptchaConfig {
	return CaptchaConfig{
		TimeoutGroupSec:   120,
		TimeoutPrivateSec: 180,
		MaxAttempts:       2,
		MinClickMs:        600,
		BudgetLimit:       6,
	}
}

func clampCaptchaConfig(c CaptchaConfig) CaptchaConfig {
	if c.TimeoutGroupSec < 30 || c.TimeoutGroupSec > 600 {
		c.TimeoutGroupSec = 120
	}
	if c.TimeoutPrivateSec < 30 || c.TimeoutPrivateSec > 600 {
		c.TimeoutPrivateSec = 180
	}
	if c.MaxAttempts < 1 || c.MaxAttempts > 3 {
		c.MaxAttempts = 2
	}
	if c.MinClickMs < 200 || c.MinClickMs > 3000 {
		c.MinClickMs = 600
	}
	if c.BudgetLimit < 2 || c.BudgetLimit > 20 {
		c.BudgetLimit = 6
	}
	return c
}

func (m MySQL) CaptchaConfig(ctx context.Context, group int64) (CaptchaConfig, error) {
	c := DefaultCaptchaConfig()
	err := m.DB.QueryRowContext(ctx, `SELECT timeout_group_sec, timeout_private_sec, max_attempts, min_click_ms, budget_limit
		FROM group_captcha_config WHERE group_id=?`, group).
		Scan(&c.TimeoutGroupSec, &c.TimeoutPrivateSec, &c.MaxAttempts, &c.MinClickMs, &c.BudgetLimit)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		return c, nil
	}
	return clampCaptchaConfig(c), err
}

func (m MySQL) SaveCaptchaConfig(ctx context.Context, group int64, c CaptchaConfig) error {
	c = clampCaptchaConfig(c)
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_captcha_config
		(group_id, timeout_group_sec, timeout_private_sec, max_attempts, min_click_ms, budget_limit)
		VALUES(?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		timeout_group_sec=VALUES(timeout_group_sec), timeout_private_sec=VALUES(timeout_private_sec),
		max_attempts=VALUES(max_attempts), min_click_ms=VALUES(min_click_ms), budget_limit=VALUES(budget_limit)`,
		group, c.TimeoutGroupSec, c.TimeoutPrivateSec, c.MaxAttempts, c.MinClickMs, c.BudgetLimit)
	return err
}

func (m MySQL) SaveVerifySentAt(ctx context.Context, id, sentAtMs int64, promptID int) error {
	_, err := m.DB.ExecContext(ctx, "UPDATE reze_verify SET prompt_id=?, sent_at_ms=? WHERE id=? AND state='pending'",
		promptID, sentAtMs, id)
	return err
}

func (m MySQL) RecordVerifyAttempt(ctx context.Context, id int64, attempts int, sentAtMs int64, promptID int) error {
	_, err := m.DB.ExecContext(ctx, "UPDATE reze_verify SET attempts=?, sent_at_ms=?, prompt_id=? WHERE id=? AND state='pending'",
		attempts, sentAtMs, promptID, id)
	return err
}

func (m MySQL) VerifyBudget(ctx context.Context, group, user int64) (VerifyBudget, error) {
	b := VerifyBudget{GroupID: group, UserID: user}
	err := m.DB.QueryRowContext(ctx, `SELECT fail_count, window_start, cooldown_until
		FROM verify_budget WHERE group_id=? AND user_id=?`, group, user).
		Scan(&b.FailCount, &b.WindowStart, &b.CooldownUntil)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		return b, nil
	}
	return b, err
}

// IncrementVerifyBudget adds 1 failure within a 24h rolling window and sets a 24h cooldown
// when fail_count reaches budgetLimit.
func (m MySQL) IncrementVerifyBudget(ctx context.Context, group, user int64, now int64, budgetLimit int) (VerifyBudget, bool, error) {
	if budgetLimit < 2 {
		budgetLimit = 6
	}
	b, err := m.VerifyBudget(ctx, group, user)
	if err != nil {
		return b, false, err
	}
	const day = int64(86400)
	if b.WindowStart == 0 || now-b.WindowStart >= day {
		b.FailCount = 1
		b.WindowStart = now
		b.CooldownUntil = 0
	} else {
		b.FailCount++
	}
	exhausted := b.FailCount >= budgetLimit
	if exhausted {
		b.CooldownUntil = now + day
	}
	_, err = m.DB.ExecContext(ctx, `INSERT INTO verify_budget(group_id, user_id, fail_count, window_start, cooldown_until)
		VALUES(?,?,?,?,?) ON DUPLICATE KEY UPDATE
		fail_count=VALUES(fail_count), window_start=VALUES(window_start), cooldown_until=VALUES(cooldown_until)`,
		group, user, b.FailCount, b.WindowStart, b.CooldownUntil)
	return b, exhausted, err
}

func (m MySQL) PendingLegacyVerifications(ctx context.Context) ([]Verification, error) {
	rows, err := m.DB.QueryContext(ctx, "SELECT "+verifyFields+" FROM reze_verify WHERE state='pending' AND mode NOT IN ('dynamic_grid','manualVerify') ORDER BY id LIMIT 100")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []Verification
	for rows.Next() {
		v, err := readVerification(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, v)
	}
	return list, rows.Err()
}

func (m MySQL) migrateDynamicGrid(ctx context.Context) error {
	for _, col := range []struct{ name, def string }{
		{"sent_at_ms", "BIGINT NOT NULL DEFAULT 0"},
		{"attempts", "INT NOT NULL DEFAULT 0"},
		{"max_attempts", "INT NOT NULL DEFAULT 2"},
		{"min_click_ms", "INT NOT NULL DEFAULT 600"},
		{"delivery_mode", "VARCHAR(16) NOT NULL DEFAULT 'group'"},
	} {
		if err := m.ensureColumn(ctx, "reze_verify", col.name, col.def); err != nil {
			return err
		}
	}
	return m.once(ctx, "migrate-v032-dynamic-grid", func(tx *sql.Tx) error {
		now := time.Now().Unix()
		if _, err := tx.ExecContext(ctx, `INSERT IGNORE INTO reze_migration_backup_v032(group_id, old_captcha_mode, backed_up_at)
			SELECT groupId, captchaMode, ? FROM groupinfo WHERE captchaMode <> 'dynamic_grid'`, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE groupinfo SET captchaMode='dynamic_grid' WHERE captchaMode <> 'dynamic_grid'`); err != nil {
			return err
		}
		return nil
	})
}
