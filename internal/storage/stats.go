package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

type FederationConfig struct {
	GroupID      int64
	FederationID string
	SyncBan      bool
	SyncUnban    bool
}

type DailyStats struct {
	Joins          int
	VerifyPass     int
	VerifyTimeout  int
	VerifyRush     int
	BlockAd        int
	BlockLink      int
	BlockBlacklist int
	BlockRaid      int
	BlockImg       int
	BlockProfile   int
	Appeals        int
	Revoked        int
}

var statsFederationSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_federation (
		group_id BIGINT PRIMARY KEY,
		federation_id VARCHAR(64) NOT NULL DEFAULT '',
		sync_ban BOOLEAN NOT NULL DEFAULT FALSE,
		sync_unban BOOLEAN NOT NULL DEFAULT FALSE,
		KEY idx_fed_id(federation_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS group_daily_stats (
		group_id BIGINT NOT NULL,
		day CHAR(10) NOT NULL,
		joins INT NOT NULL DEFAULT 0,
		verify_pass INT NOT NULL DEFAULT 0,
		verify_timeout INT NOT NULL DEFAULT 0,
		verify_rush INT NOT NULL DEFAULT 0,
		block_ad INT NOT NULL DEFAULT 0,
		block_link INT NOT NULL DEFAULT 0,
		block_blacklist INT NOT NULL DEFAULT 0,
		block_raid INT NOT NULL DEFAULT 0,
		block_img INT NOT NULL DEFAULT 0,
		block_profile INT NOT NULL DEFAULT 0,
		appeals INT NOT NULL DEFAULT 0,
		revoked INT NOT NULL DEFAULT 0,
		PRIMARY KEY(group_id, day)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func (m MySQL) migrateFederation(ctx context.Context) error {
	var hasGlobalBan bool
	if err := m.DB.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM information_schema.tables WHERE table_schema=DATABASE() AND table_name='globalban')").Scan(&hasGlobalBan); err != nil || !hasGlobalBan {
		return nil
	}
	for _, col := range []struct{ name, def string }{
		{"source_group_id", "BIGINT NOT NULL DEFAULT 0"},
		{"federation_id", "VARCHAR(64) NOT NULL DEFAULT ''"},
		{"operator_id", "BIGINT NOT NULL DEFAULT 0"},
		{"status", "VARCHAR(16) NOT NULL DEFAULT 'active'"},
		{"updated_at", "BIGINT NOT NULL DEFAULT 0"},
	} {
		if err := m.ensureColumn(ctx, "globalban", col.name, col.def); err != nil {
			return err
		}
	}
	return nil
}

func (m MySQL) FederationConfig(ctx context.Context, group int64) (FederationConfig, error) {
	c := FederationConfig{GroupID: group}
	err := m.DB.QueryRowContext(ctx, `SELECT federation_id, sync_ban, sync_unban
		FROM group_federation WHERE group_id=?`, group).
		Scan(&c.FederationID, &c.SyncBan, &c.SyncUnban)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		return c, nil
	}
	return c, err
}

func (m MySQL) SaveFederationConfig(ctx context.Context, c FederationConfig) error {
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_federation(group_id, federation_id, sync_ban, sync_unban)
		VALUES(?,?,?,?) ON DUPLICATE KEY UPDATE
		federation_id=VALUES(federation_id), sync_ban=VALUES(sync_ban), sync_unban=VALUES(sync_unban)`,
		c.GroupID, clip(c.FederationID, 64), c.SyncBan, c.SyncUnban)
	return err
}

func (m MySQL) FederationPeers(ctx context.Context, fedID string, excludeGroup int64) ([]int64, error) {
	if fedID == "" {
		return nil, nil
	}
	rows, err := m.DB.QueryContext(ctx, `SELECT group_id FROM group_federation
		WHERE federation_id=? AND group_id<>?`, fedID, excludeGroup)
	if err != nil {
		if optional(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var peers []int64
	for rows.Next() {
		var gid int64
		if err := rows.Scan(&gid); err != nil {
			return nil, err
		}
		peers = append(peers, gid)
	}
	return peers, rows.Err()
}

func (m MySQL) UpsertGlobalBan(ctx context.Context, userID, sourceGroup, operator int64, fedID, reason string) error {
	now := time.Now().Unix()
	createStr := time.Unix(now, 0).Format("2006-01-02 15:04:05")
	_, err := m.DB.ExecContext(ctx, `INSERT INTO globalban(userId, reason, sourceGroupId, createTime, source_group_id, federation_id, operator_id, status, updated_at)
		VALUES(?,?,?,?,?,?,?,'active',?) ON DUPLICATE KEY UPDATE
		reason=VALUES(reason), sourceGroupId=VALUES(sourceGroupId), source_group_id=VALUES(source_group_id),
		federation_id=VALUES(federation_id), operator_id=VALUES(operator_id), status='active', updated_at=VALUES(updated_at)`,
		groupKey(userID), clip(reason, 480), groupKey(sourceGroup), createStr, sourceGroup, clip(fedID, 64), operator, now)
	if optional(err) {
		return nil
	}
	return err
}

func (m MySQL) RevokeGlobalBan(ctx context.Context, userID int64, fedID string) error {
	now := time.Now().Unix()
	_, err := m.DB.ExecContext(ctx, `UPDATE globalban SET status='revoked', updated_at=?
		WHERE userId=? AND (COALESCE(federation_id, '')='' OR federation_id COLLATE utf8mb4_bin = ? COLLATE utf8mb4_bin)`,
		now, groupKey(userID), fedID)
	if optional(err) {
		return nil
	}
	return err
}

// isGlobalBannedForGroup checks whether userID has an active globalban that applies
// to group: legacy rows with empty federation_id apply everywhere; federation-scoped
// rows apply ONLY to groups explicitly bound to the same federation_id with sync_ban=TRUE.
// Explicit COLLATE utf8mb4_bin avoids Error 1267 when joining legacy utf8mb4_general_ci
// globalban with MySQL 8.x utf8mb4_0900_ai_ci group_federation tables.
func (m MySQL) isGlobalBannedForGroup(ctx context.Context, group, user int64) (bool, error) {
	var blocked bool
	err := m.DB.QueryRowContext(ctx, `SELECT EXISTS(
		SELECT 1 FROM globalban g
		LEFT JOIN group_federation f ON f.group_id=?
		WHERE g.userId=?
		  AND COALESCE(g.status, 'active') COLLATE utf8mb4_bin = 'active'
		  AND (
		      COALESCE(g.federation_id, '') = ''
		      OR (COALESCE(f.federation_id, '') COLLATE utf8mb4_bin = g.federation_id COLLATE utf8mb4_bin AND COALESCE(f.sync_ban, FALSE) = TRUE)
		  )
	)`, group, groupKey(user)).Scan(&blocked)
	if optional(err) {
		return false, nil
	}
	return blocked, err
}

var allowedStatFields = map[string]bool{
	"joins": true, "verify_pass": true, "verify_timeout": true, "verify_rush": true,
	"block_ad": true, "block_link": true, "block_blacklist": true, "block_raid": true,
	"block_img": true, "block_profile": true, "appeals": true, "revoked": true,
}

func (m MySQL) AddDailyStat(ctx context.Context, group int64, day, field string, delta int) error {
	if !allowedStatFields[field] || delta == 0 {
		return nil
	}
	query := fmt.Sprintf(`INSERT INTO group_daily_stats(group_id, day, %s) VALUES(?,?,?)
		ON DUPLICATE KEY UPDATE %s=%s+VALUES(%s)`, field, field, field, field)
	_, err := m.DB.ExecContext(ctx, query, group, day, delta)
	if optional(err) {
		return nil
	}
	return err
}

func (m MySQL) QueryDailyStats(ctx context.Context, group int64, sinceDay string) (DailyStats, error) {
	var s DailyStats
	err := m.DB.QueryRowContext(ctx, `SELECT
		COALESCE(SUM(joins),0), COALESCE(SUM(verify_pass),0), COALESCE(SUM(verify_timeout),0), COALESCE(SUM(verify_rush),0),
		COALESCE(SUM(block_ad),0), COALESCE(SUM(block_link),0), COALESCE(SUM(block_blacklist),0), COALESCE(SUM(block_raid),0),
		COALESCE(SUM(block_img),0), COALESCE(SUM(block_profile),0), COALESCE(SUM(appeals),0), COALESCE(SUM(revoked),0)
		FROM group_daily_stats WHERE group_id=? AND day>=?`, group, sinceDay).
		Scan(&s.Joins, &s.VerifyPass, &s.VerifyTimeout, &s.VerifyRush,
			&s.BlockAd, &s.BlockLink, &s.BlockBlacklist, &s.BlockRaid,
			&s.BlockImg, &s.BlockProfile, &s.Appeals, &s.Revoked)
	if optional(err) {
		return s, nil
	}
	return s, err
}
