package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"

	"discareer.co.uk/core-api/internal/domain"
)

// UpsertDevice serializes concurrent device upserts per user via SELECT ... FOR UPDATE on users
// so no new UNIQUE index migration is required on discareer-dev.
func (r *UserRepo) UpsertDevice(
	ctx context.Context,
	userID int64,
	patch domain.DeviceSettingsPatch,
	actor string,
	nowUnix int64,
) (*domain.UserDevice, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin upsert device tx: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	var lockedUserID int64
	if err := tx.QueryRow(ctx, `SELECT id FROM users WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`, userID).Scan(&lockedUserID); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, domain.ErrUserNotFound
		}
		return nil, err
	}

	safeActor := domain.TruncateAuditActor(actor, domain.MaxAuditActorRunes)

	var existingID int64
	err = tx.QueryRow(ctx, `SELECT id FROM user_devices WHERE user_id = $1 AND device_id = $2 LIMIT 1`, userID, patch.DeviceID).Scan(&existingID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	var dev *domain.UserDevice
	if errors.Is(err, pgx.ErrNoRows) {
		settingsJSON := "{}"
		if patch.Settings != nil {
			raw, mErr := json.Marshal(patch.Settings)
			if mErr != nil {
				return nil, fmt.Errorf("marshal device settings: %w", mErr)
			}
			settingsJSON = string(raw)
		}
		notifJSON := "{}"
		if patch.NotificationPreferences != nil {
			raw, mErr := json.Marshal(patch.NotificationPreferences)
			if mErr != nil {
				return nil, fmt.Errorf("marshal notification preferences: %w", mErr)
			}
			notifJSON = string(raw)
		}

		const insertSQL = `
			INSERT INTO user_devices (
				user_id, device_id, device_name, device_type, device_model,
				device_os_version, app_version, fcm_token, is_active, last_active_at,
				settings, notification_preferences,
				created_at, updated_at, created_by, last_modified_by
			) VALUES (
				$1, $2, $3, $4, $5,
				$6, $7, $8, true, $9,
				$10::jsonb, $11::jsonb,
				$9, $9, $12, $12
			)
			RETURNING id, user_id, device_id, device_name, device_type, device_model,
			          device_os_version, app_version, fcm_token, COALESCE(is_active, true),
			          last_active_at, COALESCE(settings, '{}'::jsonb), COALESCE(notification_preferences, '{}'::jsonb)
		`
		dev, err = scanDevice(tx.QueryRow(ctx, insertSQL,
			userID, patch.DeviceID, patch.DeviceName, patch.DeviceType, patch.DeviceModel,
			patch.DeviceOSVersion, patch.AppVersion, patch.FCMToken, nowUnix,
			settingsJSON, notifJSON, safeActor,
		))
		if err != nil {
			return nil, err
		}
	} else {
		setClauses := make([]string, 0, 12)
		args := make([]any, 0, 14)
		argIdx := 1

		addField := func(col string, val any) {
			setClauses = append(setClauses, fmt.Sprintf("%s = $%d", col, argIdx))
			args = append(args, val)
			argIdx++
		}
		if patch.DeviceName != nil {
			addField("device_name", *patch.DeviceName)
		}
		if patch.DeviceType != nil {
			addField("device_type", *patch.DeviceType)
		}
		if patch.DeviceModel != nil {
			addField("device_model", *patch.DeviceModel)
		}
		if patch.DeviceOSVersion != nil {
			addField("device_os_version", *patch.DeviceOSVersion)
		}
		if patch.AppVersion != nil {
			addField("app_version", *patch.AppVersion)
		}
		if patch.FCMToken != nil {
			addField("fcm_token", *patch.FCMToken)
		}
		if patch.Settings != nil {
			raw, mErr := json.Marshal(patch.Settings)
			if mErr != nil {
				return nil, fmt.Errorf("marshal device settings: %w", mErr)
			}
			setClauses = append(setClauses, fmt.Sprintf("settings = $%d::jsonb", argIdx))
			args = append(args, string(raw))
			argIdx++
		}
		if patch.NotificationPreferences != nil {
			raw, mErr := json.Marshal(patch.NotificationPreferences)
			if mErr != nil {
				return nil, fmt.Errorf("marshal notification preferences: %w", mErr)
			}
			setClauses = append(setClauses, fmt.Sprintf("notification_preferences = $%d::jsonb", argIdx))
			args = append(args, string(raw))
			argIdx++
		}
		addField("last_active_at", nowUnix)
		addField("updated_at", nowUnix)
		addField("last_modified_by", safeActor)
		args = append(args, existingID)

		updateSQL := fmt.Sprintf(`
			UPDATE user_devices
			SET %s
			WHERE id = $%d
			RETURNING id, user_id, device_id, device_name, device_type, device_model,
			          device_os_version, app_version, fcm_token, COALESCE(is_active, true),
			          last_active_at, COALESCE(settings, '{}'::jsonb), COALESCE(notification_preferences, '{}'::jsonb)
		`, strings.Join(setClauses, ", "), argIdx)

		dev, err = scanDevice(tx.QueryRow(ctx, updateSQL, args...))
		if err != nil {
			return nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit upsert device tx: %w", err)
	}
	return dev, nil
}

func scanDevice(row pgx.Row) (*domain.UserDevice, error) {
	var d domain.UserDevice
	var settingsRaw, notifRaw []byte
	if err := row.Scan(
		&d.ID,
		&d.UserID,
		&d.DeviceID,
		&d.DeviceName,
		&d.DeviceType,
		&d.DeviceModel,
		&d.DeviceOSVersion,
		&d.AppVersion,
		&d.FCMToken,
		&d.IsActive,
		&d.LastActiveAt,
		&settingsRaw,
		&notifRaw,
	); err != nil {
		return nil, err
	}
	d.Settings = decodeMapJSON(settingsRaw)
	d.NotificationPreferences = decodeMapJSON(notifRaw)
	return &d, nil
}
