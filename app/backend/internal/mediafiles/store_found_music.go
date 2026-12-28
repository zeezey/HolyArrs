package mediafiles

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
)

// SlotStillEmptyTx is true while the slot belongs to the version, holds no
// file and is not removed.
func SlotStillEmptyTx(ctx context.Context, tx *sql.Tx, slotID, versionID int64) (bool, error) {
	var free int
	err := tx.QueryRowContext(ctx, "SELECT count(*) FROM slots WHERE id = ? AND version_id = ? AND file_id IS NULL AND state != 'removed'", slotID, versionID).Scan(&free)
	return free > 0, err
}

// SlotStillEmpty is SlotStillEmptyTx outside a transaction.
func SlotStillEmpty(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}, slotID, versionID int64) (bool, error) {
	var free int
	err := db.QueryRowContext(ctx, "SELECT count(*) FROM slots WHERE id = ? AND version_id = ? AND file_id IS NULL AND state != 'removed'", slotID, versionID).Scan(&free)
	return free > 0, err
}

// SetReleaseNameTx sets the release name a file is shown with.
func SetReleaseNameTx(ctx context.Context, tx *sql.Tx, fileID int64, release string) error {
	_, err := tx.ExecContext(ctx, "UPDATE files SET release_name = ? WHERE id = ?", release, fileID)
	return err
}

// FileAtTx is the File a Version has at a path, other than a gone one: its
// id, 0 when there is none, and open when a scan recorded it, it fills no
// track yet and no person has set it aside, so an import may still link it.
func FileAtTx(ctx context.Context, tx *sql.Tx, versionID int64, rel string) (id int64, open bool, err error) {
	err = tx.QueryRowContext(ctx, `SELECT id, origin = 'found' AND state = 'present' AND role = 'main' AND protected = 0 AND leftover_dismissed = 0 AND slot_ids = '[]'
		AND (leftover_reason IS NULL OR leftover_reason = 'missing_from_disk' OR substr(leftover_reason, 1, 6) = 'music_') AND NOT `+FillsListed("files")+`
		FROM files WHERE version_id = ? AND relative_path = ? AND state != 'gone'`, versionID, rel).Scan(&id, &open)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, open, err
}

// LinkedTrack is a track's Slot that holds a file: the track's album and the
// file's path.
type LinkedTrack struct {
	PartID int64
	Path   string
}

// LinkedTracks are the tracks of a Version that hold a file on disk.
func LinkedTracks(ctx context.Context, db *sql.DB, versionID int64) ([]LinkedTrack, error) {
	rows, err := db.QueryContext(ctx, `SELECT i.part_id, f.relative_path FROM slots s JOIN items i ON i.id = s.item_id JOIN files f ON f.id = s.file_id
		WHERE s.version_id = ? AND s.state != 'removed' AND i.kind = 'track' AND f.state = 'present'`, versionID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []LinkedTrack
	for rows.Next() {
		var l LinkedTrack
		if err := rows.Scan(&l.PartID, &l.Path); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// FillAdoptedSlotTx makes a newly recorded adopted File the file of a Slot.
func FillAdoptedSlotTx(ctx context.Context, tx *sql.Tx, slotID, fileID int64, goodEnough bool, state SlotState, why string) error {
	_, err := tx.ExecContext(ctx, `UPDATE slots SET file_id = ?, good_enough = ?, state = ?, last_reason = ?, held_release_id = NULL WHERE id = ? AND state != 'removed'`,
		fileID, goodEnough, string(state), why, slotID)
	return err
}

// AdoptedFilesOnItems are the adopted, unprotected Files that fill a Slot of
// one of these Items in a Version.
func AdoptedFilesOnItems(ctx context.Context, tx *sql.Tx, versionID int64, itemIDs []int64) ([]int64, error) {
	raw, _ := json.Marshal(itemIDs)
	rows, err := tx.QueryContext(ctx, `SELECT DISTINCT f.id FROM slots s JOIN files f ON f.id = s.file_id
		WHERE s.version_id = ? AND s.item_id IN (SELECT value FROM json_each(?)) AND f.origin = 'adopted' AND f.protected = 0`, versionID, string(raw))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// SlotFileTx is the File a Slot holds: its id, 0 when it holds none or the
// Slot is removed, and its path.
func SlotFileTx(ctx context.Context, tx *sql.Tx, slotID, versionID int64) (id int64, rel string, err error) {
	err = tx.QueryRowContext(ctx, `SELECT f.id, f.relative_path FROM slots s JOIN files f ON f.id = s.file_id
		WHERE s.id = ? AND s.version_id = ? AND s.state != 'removed'`, slotID, versionID).Scan(&id, &rel)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return id, rel, err
}

// FreeAbsentFileTx marks a File that is not on disk missing and empties the
// Slots it filled; a protected one keeps them. It reports whether it did.
func FreeAbsentFileTx(ctx context.Context, tx *sql.Tx, fileID int64, now time.Time, by database.Actor) (bool, error) {
	if _, err := tx.ExecContext(ctx, "UPDATE files SET state = 'missing' WHERE id = ? AND state = 'present' AND protected = 0", fileID); err != nil {
		return false, err
	}
	return UnlinkMissingTx(ctx, tx, fileID, now, by)
}
