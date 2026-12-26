package storage

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type ImgScanConfig struct {
	Enabled       bool
	QREnabled     bool
	PHashEnabled  bool
	VLMEnabled    bool
	NewbieOnly    bool
	DailyVLMQuota int
}

type SpamImageHash struct {
	ID               int64
	GroupID          int64
	AlgoVer          string
	PHashU64         uint64
	SourceSanctionID int64
	CreatedAt        int64
}

var imgScanSchema = []string{
	`CREATE TABLE IF NOT EXISTS group_imgscan_config (
		group_id BIGINT PRIMARY KEY,
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		qr_enabled BOOLEAN NOT NULL DEFAULT TRUE,
		phash_enabled BOOLEAN NOT NULL DEFAULT TRUE,
		vlm_enabled BOOLEAN NOT NULL DEFAULT FALSE,
		newbie_only BOOLEAN NOT NULL DEFAULT TRUE,
		daily_vlm_quota INT NOT NULL DEFAULT 100
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
	`CREATE TABLE IF NOT EXISTS spam_image_hash (
		id BIGINT AUTO_INCREMENT PRIMARY KEY,
		group_id BIGINT NOT NULL DEFAULT 0,
		algo_ver VARCHAR(24) NOT NULL DEFAULT 'phash-v1',
		phash_u64 BIGINT UNSIGNED NOT NULL,
		source_sanction_id BIGINT NOT NULL DEFAULT 0,
		created_at BIGINT NOT NULL DEFAULT 0,
		KEY idx_sih_group(group_id, algo_ver),
		KEY idx_sih_sanction(source_sanction_id)
	) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4`,
}

func DefaultImgScanConfig() ImgScanConfig {
	return ImgScanConfig{
		Enabled:       true,
		QREnabled:     true,
		PHashEnabled:  true,
		VLMEnabled:    false,
		NewbieOnly:    true,
		DailyVLMQuota: 100,
	}
}

func (m MySQL) ImgScanConfig(ctx context.Context, group int64) (ImgScanConfig, error) {
	c := DefaultImgScanConfig()
	err := m.DB.QueryRowContext(ctx, `SELECT enabled, qr_enabled, phash_enabled, vlm_enabled, newbie_only, daily_vlm_quota
		FROM group_imgscan_config WHERE group_id=?`, group).
		Scan(&c.Enabled, &c.QREnabled, &c.PHashEnabled, &c.VLMEnabled, &c.NewbieOnly, &c.DailyVLMQuota)
	if errors.Is(err, sql.ErrNoRows) || optional(err) {
		return c, nil
	}
	return c, err
}

func (m MySQL) SaveImgScanConfig(ctx context.Context, group int64, c ImgScanConfig) error {
	if c.DailyVLMQuota < 10 || c.DailyVLMQuota > 5000 {
		c.DailyVLMQuota = 100
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO group_imgscan_config
		(group_id, enabled, qr_enabled, phash_enabled, vlm_enabled, newbie_only, daily_vlm_quota)
		VALUES(?,?,?,?,?,?,?) ON DUPLICATE KEY UPDATE
		enabled=VALUES(enabled), qr_enabled=VALUES(qr_enabled), phash_enabled=VALUES(phash_enabled),
		vlm_enabled=VALUES(vlm_enabled), newbie_only=VALUES(newbie_only), daily_vlm_quota=VALUES(daily_vlm_quota)`,
		group, c.Enabled, c.QREnabled, c.PHashEnabled, c.VLMEnabled, c.NewbieOnly, c.DailyVLMQuota)
	return err
}

func (m MySQL) SpamImageHashes(ctx context.Context, group int64, algoVer string) ([]SpamImageHash, error) {
	rows, err := m.DB.QueryContext(ctx, `SELECT id, group_id, algo_ver, phash_u64, source_sanction_id, created_at
		FROM spam_image_hash WHERE (group_id=0 OR group_id=?) AND algo_ver=? ORDER BY id DESC LIMIT 1000`,
		group, algoVer)
	if err != nil {
		if optional(err) {
			return nil, nil
		}
		return nil, err
	}
	defer rows.Close()
	var out []SpamImageHash
	for rows.Next() {
		var h SpamImageHash
		if err := rows.Scan(&h.ID, &h.GroupID, &h.AlgoVer, &h.PHashU64, &h.SourceSanctionID, &h.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, h)
	}
	return out, rows.Err()
}

func (m MySQL) AddSpamImageHash(ctx context.Context, h SpamImageHash) error {
	if h.AlgoVer == "" {
		h.AlgoVer = "phash-v1"
	}
	if h.CreatedAt == 0 {
		h.CreatedAt = time.Now().Unix()
	}
	_, err := m.DB.ExecContext(ctx, `INSERT INTO spam_image_hash(group_id, algo_ver, phash_u64, source_sanction_id, created_at)
		VALUES(?,?,?,?,?)`, h.GroupID, h.AlgoVer, h.PHashU64, h.SourceSanctionID, h.CreatedAt)
	return err
}

func (m MySQL) DeleteSpamImageHashBySanction(ctx context.Context, sanctionID int64) error {
	if sanctionID <= 0 {
		return nil
	}
	_, err := m.DB.ExecContext(ctx, "DELETE FROM spam_image_hash WHERE source_sanction_id=?", sanctionID)
	return err
}
