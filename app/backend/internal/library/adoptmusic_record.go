package library

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// recordAlbumFiles makes each matched file of one album folder the file of
// its track. Adding the artist queues a scan of the folder that runs beside
// the import, so a file may be recorded, or linked, already.
func (s *Service) recordAlbumFiles(ctx context.Context, lf mediafiles.LibraryFolder, t mediafiles.Title, v mediafiles.Version, pr mediafiles.PickRules,
	a *MusicAdoption, albumFolder string, files []AdoptTrackFile, by domain.Actor) error {
	empty, err := mediafiles.EmptySlotIDs(ctx, s.Store.Read(), v.ID)
	if err != nil {
		return err
	}
	formats := make(map[string]string, len(files))
	for _, f := range files {
		if f.slot != 0 && empty[f.slot] {
			formats[f.Path] = adoptedFormat(filepath.Join(lf.Path, filepath.FromSlash(f.Path)), strings.ToLower(path.Ext(f.Path)))
		}
	}
	// A scan looks a path up and saves it later, holding the file lock.
	unlock, err := s.Store.LockFilesCtx(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	return s.Store.Write(ctx, func(tx *sql.Tx) error {
		for _, f := range files {
			if f.slot == 0 {
				a.Unknown = append(a.Unknown, f.Path+": "+f.Why)
				continue
			}
			id, open, err := mediafiles.FileAtTx(ctx, tx, v.ID, f.Path)
			if err != nil {
				return err
			}
			if id != 0 && !open {
				continue // linked already, or set aside by a person
			}
			free, err := s.slotTakes(ctx, tx, lf, f.slot, v.ID, by)
			if err != nil {
				return err
			}
			if !free {
				a.Unknown = append(a.Unknown, f.Path+": the track already has a file")
				continue
			}
			ext := strings.ToLower(path.Ext(f.Path))
			format := formats[f.Path]
			if format == "" {
				format = adoptedFormat(filepath.Join(lf.Path, filepath.FromSlash(f.Path)), ext)
			}
			release := albumFolder + " [" + format + "]"
			ge := mediafiles.ReachesGoodEnough(release, pr.Body)
			state, why := mediafiles.SlotInLibrary, "adopted from "+a.FolderName
			if !ge && v.KeepUpToDate && t.KeepUpToDate {
				state, why = mediafiles.SlotBetterWanted, "adopted below good enough, so a better copy is sought"
			}
			if id != 0 {
				if err := mediafiles.SetReleaseNameTx(ctx, tx, id, release); err != nil {
					return err
				}
				if err := mediafiles.LinkFileInPlaceTx(ctx, tx, id, []int64{f.slot}, ge, state, why, HoldingSlots, s.now(), by); err != nil {
					return err
				}
				continue
			}
			file := &mediafiles.File{SlotIDs: []int64{f.slot}, VersionID: v.ID, RelativePath: f.Path, Size: f.Size, AddedAt: s.now(),
				Quality: mediafiles.Quality{Source: strings.TrimPrefix(ext, ".")}, Languages: []string{}, MediaInfo: map[string]any{},
				ReleaseName: &release, Origin: "adopted", PlacedBy: "none", Role: "main", State: "present"}
			fileID, err := mediafiles.InsertFoundTx(ctx, tx, lf.ID, file, by)
			if err != nil {
				return err
			}
			if err := mediafiles.FillAdoptedSlotTx(ctx, tx, f.slot, fileID, ge, state, why); err != nil {
				return err
			}
		}
		return nil
	})
}

// slotTakes says a track's Slot can take a file: it holds none, or the one it
// holds is no longer on disk, which is then marked missing and let go.
func (s *Service) slotTakes(ctx context.Context, tx *sql.Tx, lf mediafiles.LibraryFolder, slotID, versionID int64, by domain.Actor) (bool, error) {
	id, rel, err := mediafiles.SlotFileTx(ctx, tx, slotID, versionID)
	if err != nil {
		return false, err
	}
	if id != 0 && absent(lf, rel) {
		if _, err := mediafiles.FreeAbsentFileTx(ctx, tx, id, s.now(), by); err != nil {
			return false, err
		}
	}
	return mediafiles.SlotStillEmptyTx(ctx, tx, slotID, versionID)
}

// absent says there is nothing at the Library-relative path. A path that
// cannot be read is not taken to be gone.
func absent(lf mediafiles.LibraryFolder, rel string) bool {
	_, err := os.Lstat(filepath.Join(lf.Path, filepath.FromSlash(rel)))
	return errors.Is(err, fs.ErrNotExist)
}

// countLinked sets what an import says it brought in: the tracks of the
// artist's folder that hold a file on disk, whether the import or a scan
// linked it. Before the import the artist was not in the Library; files kept
// from when it was deleted count again.
func (s *Service) countLinked(ctx context.Context, lf mediafiles.LibraryFolder, v mediafiles.Version, a *MusicAdoption) error {
	linked, err := mediafiles.LinkedTracks(ctx, s.Store.Read(), v.ID)
	if err != nil {
		return err
	}
	albums := map[int64]bool{}
	for _, l := range linked {
		if !strings.HasPrefix(l.Path, v.FolderName+"/") || absent(lf, l.Path) {
			continue
		}
		a.Adopted++
		albums[l.PartID] = true
		// A file linked by another route was not left alone.
		a.Unknown = slices.DeleteFunc(a.Unknown, func(u string) bool { return strings.HasPrefix(u, l.Path+": ") })
	}
	a.Albums = len(albums)
	return nil
}
