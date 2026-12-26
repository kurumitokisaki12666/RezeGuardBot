package storage

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

type AntiRaidConfig struct {
	Enabled         bool
	BurstLimit      int     // 0 = auto by group size, manual 5-50
	BurstWindowSec  int     // default 60
	SlowHourlyLimit int     // default 50
	SlowFailRatio   float64 // default 0.60
	Action          string  // "restrict", "kick", "temp_ban"
	DurationSec     int     // default 1800
	CooldownSec     int     // default 600
}

type RaidJoinLog struct {
	ID            int64
	GroupID       int64
	UserID        int64
	FirstName     string
	JoinedAt      int64
	VerifyState   string
	MessagesCount int
	HasAvatar     bool
	BatchID       string
}

var antiRaidSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_antiraid_config (
		group_id BIGINT PRIMARY KEY,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		burst_limit INT NOT NULL DEFAULT 0,
		burst_window_sec INT NOT NULL DEFAULT 60,
		slow_hourly_limit INT NOT NULL DEFAULT 50,
		slow_fail_ratio DOUBLE NOT NULL DEFAULT 0.60,
		action VARCHAR(16) NOT NULL DEFAULT 'restrict',
		duration_sec INT NOT NULL DEFAULT 1800,
		cooldown_sec INT NOT NULL DEFAULT 600
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS raid_join_log (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		group_id BIGINT NOT NULL,
		user_id BIGINT NOT NULL,
		first_name VARCHAR(128) NOT NULL DEFAULT '',
		joined_at BIGINT NOT NULL,
		verify_state VARCHAR(24) NOT NULL DEFAULT 'pending',
		messages_count INT NOT NULL DEFAULT 0,
		has_avatar BOOLEAN NOT NULL DEFAULT FALSE,
		batch_id VARCHAR(64) NOT NULL DEFAULT '',
		KEY idx_rjl_group_time(group_id, joined_at),
		KEY idx_rjl_batch(batch_id),
		KEY idx_rjl_expiry(joined_at)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func DefaultAntiRaidConfig() AntiRaidConfig {
	return AntiRaidConfig{
		Enabled:         true,
		BurstLimit:      0,
		BurstWindowSec:  60,
		SlowHourlyLimit: 50,
		SlowFailRatio:   0.60,
		Action:          "restrict",
		DurationSec:     1800,
		CooldownSec:     600,
	}
}

func (m MySQL) migrateAntiRaid(ctx context.Context) error {
	for _, col := range []struct{ name, def string }{
		{"trigger_type", "VARCHAR(24) NOT NULL DEFAULT 'matrix'"},
		{"affected_count", "INT NOT NULL DEFAULT 0"},
		{"cleanup_batch_id", "VARCHAR(64) NOT NULL DEFAULT ''"},
		{"started_at", "BIGINT NOT NULL DEFAULT 0"},
	} {
		if err := m.ensureColumn(ctx, "raid_incident", col.name, col.def); err != nil {
			return err
		}
	}
	return nil
}

func (m MySQL) AntiRaidConfig(ctx context.Context, group int64) (AntiRaidConfig, error) {
	c := DefaultAntiRaidConfig()
	err := m.DB.QueryRowContext(ctx, `SELECT enabled, burst_limit, burst_window_sec, slow_hourly_limit,
		slow_fail_ratio, action, duration_sec, cooldown_sec FROM group_antiraid_config WHERE group_id=?`, group).
		Scan(&c.Enabled, &c.BurstLimit, &c.BurstWindowSec, &c.SlowHourlyLimit, &c.SlowFailRatio, &c.Action, &c.DurationSec, &c.CooldownSec)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		// Reuse legacy groupinfo.antiRaidFlag / antiRaidSetting when no row exists.
		var flag, setting string
		legErr := m.DB.QueryRowContext(ctx, "SELECT COALESCE(antiRaidFlag,'open'), COALESCE(antiRaidSetting,'') FROM groupinfo WHERE groupId=? LIMIT 1", groupKey(group)).
			Scan(&flag, &setting)
		if legErr == nil {
			if flag == "close" {
				c.Enabled = false
			}
			if secStr, limStr, ok := strings.Cut(setting, ","); ok {
				if sec, e1 := strconv.Atoi(strings.TrimSpace(secStr)); e1 == nil && sec >= 10 && sec <= 300 {
					c.BurstWindowSec = sec
				}
				if lim, e2 := strconv.Atoi(strings.TrimSpace(limStr)); e2 == nil && lim >= 5 && lim <= 50 {
					c.BurstLimit = lim
				}
			}
		}
		return c, nil
	}
	if c.Action != "restrict" && c.Action != "kick" && c.Action != "temp_ban" {
		c.Action = "restrict"
	}
	return c, err
}

func (m MySQL) SaveAntiRaidConfig(ctx context.Context, group int64, c AntiRaidConfig) error {
	if c.Action != "restrict" && c.Action != "kick" && c.Action != "temp_ban" {
		c.Action = "restrict"
	}
	if c.BurstWindowSec < 10 || c.BurstWindowSec > 300 {
		c.BurstWindowSec = 60
	}
	if c.BurstLimit != 0 && (c.BurstLimit < 5 || c.BurstLimit > 50) {
		c.BurstLimit = 0
	}
	if c.DurationSec < 300 || c.DurationSec > 21600 {
		c.DurationSec = 1800
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_antiraid_config
		(group_id, enabled, burst_limit, burst_window_sec, slow_hourly_limit, slow_fail_ratio, action, duration_sec, cooldown_sec)
		VALUES(?,?,?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		enabled=VALUES(enabled), burst_limit=VALUES(burst_limit), burst_window_sec=VALUES(burst_window_sec),
		slow_hourly_limit=VALUES(slow_hourly_limit), slow_fail_ratio=VALUES(slow_fail_ratio),
		action=VALUES(action), duration_sec=VALUES(duration_sec), cooldown_sec=VALUES(cooldown_sec)`,
		group, c.Enabled, c.BurstLimit, c.BurstWindowSec, c.SlowHourlyLimit, c.SlowFailRatio, c.Action, c.DurationSec, c.CooldownSec)
	return err
}

func (m MySQL) RecordJoinLog(ctx context.Context, log RaidJoinLog) error {
	if log.JoinedAt == 0 {
		log.JoinedAt = time.Now().Unix()
	}
	if log.VerifyState == "" {
		log.VerifyState = "pending"
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO raid_join_log(group_id, user_id, first_name, joined_at, verify_state, has_avatar)
		VALUES(?,?,?,?,?,?)`, log.GroupID, log.UserID, clip(log.FirstName, 128), log.JoinedAt, log.VerifyState, log.HasAvatar)
	return err
}

func (m MySQL) UpdateJoinLogVerify(ctx context.Context, group, user int64, state string) error {
	_, err := m.DB.ExecContext(ctx, `UPDATE raid_join_log SET verify_state=?
		WHERE group_id=? AND user_id=? ORDER BY id DESC LIMIT 1`, state, group, user)
	return err
}

func (m MySQL) IncJoinLogMessage(ctx context.Context, group, user int64) error {
	_, err := m.DB.ExecContext(ctx, `UPDATE raid_join_log SET messages_count=messages_count+1
		WHERE group_id=? AND user_id=? AND joined_at>? ORDER BY id DESC LIMIT 1`, group, user, time.Now().Unix()-7*86400)
	return err
}

func (m MySQL) RecentJoinStats(ctx context.Context, group, sinceUnix int64) (total, failed int, err error) {
	err = m.DB.QueryRowContext(ctx, `SELECT COUNT(*),
		COALESCE(SUM(CASE WHEN verify_state IN ('expired','failed','penalized','kicked') THEN 1 ELSE 0 END),0)
		FROM raid_join_log WHERE group_id=? AND joined_at>=?`, group, sinceUnix).Scan(&total, &failed)
	if optional(err) {
		return 0, 0, nil
	}
	return total, failed, err
}

func (m MySQL) ListJoinLogs(ctx context.Context, group, sinceUnix, untilUnix int64, limit int) ([]RaidJoinLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := m.DB.QueryContext(ctx, `SELECT id, group_id, user_id, first_name, joined_at, verify_state, messages_count, has_avatar, batch_id
		FROM raid_join_log WHERE group_id=? AND joined_at>=? AND joined_at<=? ORDER BY joined_at DESC LIMIT ?`,
		group, sinceUnix, untilUnix, limit)
	if err != nil {
		if optional(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []RaidJoinLog
	for rows.Next() {
		var r RaidJoinLog
		if err := rows.Scan(&r.ID, &r.GroupID, &r.UserID, &r.FirstName, &r.JoinedAt, &r.VerifyState, &r.MessagesCount, &r.HasAvatar, &r.BatchID); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func (m MySQL) StartRaidIncident(ctx context.Context, group int64, triggerType string, now, endsAt int64, affected int) error {
	_, err := m.DB.ExecContext(ctx, `INSERT INTO raid_incident(group_id, ends_at, cleared_at, trigger_type, affected_count, started_at)
		VALUES(?,?,0,?,?,?) ON DUPLICATE KEY UPDATE
		ends_at=GREATEST(ends_at, VALUES(ends_at)), cleared_at=0,
		trigger_type=VALUES(trigger_type), affected_count=affected_count+VALUES(affected_count),
		started_at=IF(started_at=0 OR ends_at<=?, VALUES(started_at), started_at)`,
		group, endsAt, triggerType, affected, now, now)
	return err
}

func (m MySQL) PruneOldJoinLogs(ctx context.Context, cutoffUnix int64) error {
	_, err := m.DB.ExecContext(ctx, "DELETE FROM raid_join_log WHERE joined_at < ? LIMIT 1000", cutoffUnix)
	return err
}
