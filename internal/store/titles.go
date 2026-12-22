package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/photonring/marineris-server/internal/validate"
)

// cleanTitles makes the titles stored by earlier versions follow the rules
// they are saved with since.
func cleanTitles(ctx context.Context, tx *sql.Tx) error {
	if err := cleanSettingsTitles(ctx, tx); err != nil {
		return err
	}
	return cleanRouteTitles(ctx, tx)
}

func cleanSettingsTitles(ctx context.Context, tx *sql.Tx) error {
	var raw string
	err := tx.QueryRowContext(ctx, `SELECT value FROM settings WHERE key = ?`, settingsKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	// Only the two titles change: a setting never saved stays absent.
	all := map[string]json.RawMessage{}
	if err := json.Unmarshal([]byte(raw), &all); err != nil {
		return err
	}
	// The default brand name is stored as an empty one.
	for key, byDefault := range map[string]string{"hub_title": "Marineris", "brand_name": ""} {
		var title string
		if all[key] == nil {
			continue
		}
		if err := json.Unmarshal(all[key], &title); err != nil {
			return err
		}
		clean := validate.CleanTitle(title)
		if clean == title {
			continue
		}
		if clean == "" {
			clean = byDefault
		}
		if all[key], err = json.Marshal(clean); err != nil {
			return err
		}
	}
	b, err := json.Marshal(all)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `UPDATE settings SET value = ? WHERE key = ?`, string(b), settingsKey)
	return err
}

func cleanRouteTitles(ctx context.Context, tx *sql.Tx) error {
	type hubTexts struct {
		id              int64
		title, subtitle string
	}
	rows, err := tx.QueryContext(ctx, `SELECT id, hub_title, hub_subtitle FROM routes`)
	if err != nil {
		return err
	}
	defer rows.Close()
	var changed []hubTexts
	for rows.Next() {
		var h hubTexts
		if err := rows.Scan(&h.id, &h.title, &h.subtitle); err != nil {
			return err
		}
		clean := hubTexts{h.id, validate.CleanVisibleText(h.title), validate.CleanVisibleText(h.subtitle)}
		if clean != h {
			changed = append(changed, clean)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range changed {
		if _, err := tx.ExecContext(ctx, `UPDATE routes SET hub_title = ?, hub_subtitle = ? WHERE id = ?`, h.title, h.subtitle, h.id); err != nil {
			return err
		}
	}
	return nil
}
