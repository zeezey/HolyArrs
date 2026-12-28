package library

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/HolyArrs/holyarrs/app/backend/internal/core/database"
	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// Adding an artist queues a scan of its folder that runs beside the import.
// These tests run the two in a chosen order: countSetup stops an import after
// the artist and its albums are in, and before its files are recorded.
func countSetup(t *testing.T, more ...string) (*Service, *database.Store, mediafiles.LibraryFolder, int64, *MusicAdoption) {
	t.Helper()
	svc, s, _, lf := musicService(t)
	labMusicFolder(t, lf.Path)
	for _, f := range more {
		writeFile(t, filepath.Join(lf.Path, filepath.FromSlash(f)), "audio:"+f)
	}
	ctx := context.Background()
	a := &MusicAdoption{FolderName: "Lab Band"}
	id, _, err := svc.AddArtist(ctx, "mbid:"+labArtist, ArtistAddOptions{LibraryFolderID: lf.ID, WhyAdded: "import", Adopt: a}, domain.System)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.RefreshArtist(ctx, id, domain.System, nil); err != nil {
		t.Fatal(err)
	}
	return svc, s, lf, id, a
}

// countIs checks what the import says it brought in, and that the Library
// holds just that: one File for each linked track.
func countIs(t *testing.T, s *database.Store, a *MusicAdoption, tracks, albums, left int) {
	t.Helper()
	if a.Adopted != tracks || a.Albums != albums || len(a.Unknown) != left {
		t.Fatalf("said %d tracks in %d albums, left %q; want %d, %d, %d left", a.Adopted, a.Albums, a.Unknown, tracks, albums, left)
	}
	got := raceString(t, s, `SELECT (SELECT count(*) FROM slots WHERE file_id IS NOT NULL) || ' ' ||
		(SELECT count(*) FROM files WHERE slot_ids != '[]') || ' ' || (SELECT count(DISTINCT file_id) FROM slots WHERE file_id IS NOT NULL)`)
	if want := fmt.Sprintf("%d %d %d", tracks, tracks, tracks); got != want {
		t.Fatalf("filled slots, linked files, files in slots: %s, want %s", got, want)
	}
}

func adoptRest(t *testing.T, svc *Service, lf mediafiles.LibraryFolder, id int64, a *MusicAdoption) {
	t.Helper()
	if err := svc.adoptAlbums(context.Background(), lf, id, a, domain.System); err != nil {
		t.Fatal(err)
	}
}

func scanArtist(t *testing.T, svc *Service, id int64) {
	t.Helper()
	if _, err := svc.RescanTitle(context.Background(), id, domain.System); err != nil {
		t.Fatal(err)
	}
}

func TestMusicImportCountsTracksTheScanLinkedFirst(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	scanArtist(t, svc, id)
	if n := raceString(t, s, "SELECT count(*) FROM slots WHERE file_id IS NOT NULL"); n == "0" {
		t.Fatal("the scan linked nothing, so the test proves nothing")
	}
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 6, 2, 2)
}

// The scan records a folder's files before it links them.
func TestMusicImportLinksFilesTheScanOnlyRecorded(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	ctx := context.Background()
	var v mediafiles.Version
	vid, err := mediafiles.MainVersionID(ctx, s.Read(), id)
	if err == nil {
		err = database.Get(ctx, s.Read(), "versions", vid, &v)
	}
	if err != nil {
		t.Fatal(err)
	}
	if n, err := svc.recordFoundTracks(ctx, lf, v, map[string]bool{}, domain.System); err != nil || n != 8 {
		t.Fatalf("recorded %d %v", n, err)
	}
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 6, 2, 2)
	// The scan's second half then has nothing left to link.
	if n, err := svc.reconcileFoundTracks(ctx, lf, v, domain.System); err != nil || n != 0 {
		t.Fatalf("linked again: %d %v", n, err)
	}
	countIs(t, s, a, 6, 2, 2)
}

func TestMusicImportThenScanCountsOnce(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	adoptRest(t, svc, lf, id, a)
	scanArtist(t, svc, id)
	countIs(t, s, a, 6, 2, 2)
	if n := raceString(t, s, "SELECT count(*) FROM files"); n != "8" {
		t.Fatalf("files %s", n)
	}
	// Run again, the folder is the artist's already: nothing new is counted.
	res, err := svc.Adopt(context.Background(), lf.ID, []AdoptChoice{{Folder: "Lab Band", ID: "mbid:" + labArtist}}, domain.System)
	if err != nil || res[0].TitleID != id || res[0].Episodes != 0 {
		t.Fatalf("again %+v %v", res, err)
	}
}

// Some of an album's files are linked already: they count, the rest are linked.
func TestMusicImportCountsAPartlyLinkedAlbum(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	ctx := context.Background()
	var v mediafiles.Version
	vid, err := mediafiles.MainVersionID(ctx, s.Read(), id)
	if err == nil {
		err = database.Get(ctx, s.Read(), "versions", vid, &v)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.recordFoundTracks(ctx, lf, v, map[string]bool{}, domain.System); err != nil {
		t.Fatal(err)
	}
	raceExec(t, s, "DELETE FROM files WHERE relative_path NOT LIKE '%01 - Song m1.mp3'")
	if n, err := svc.reconcileFoundTracks(ctx, lf, v, domain.System); err != nil || n != 1 {
		t.Fatalf("linked %d %v", n, err)
	}
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 6, 2, 2)
}

// A file linked to a track from a folder the import cannot place is in the
// Library, so it counts and is not listed as left alone.
func TestMusicImportCountsAFileLinkedFromAnotherFolder(t *testing.T) {
	svc, s, lf, id, a := countSetup(t, "Lab Band/Spare/01 - Song e1.mp3")
	ep := albumsOf(t, s, id)[rgEP]
	if got, err := svc.LinkAlbumFolder(context.Background(), ep.ID, "Spare", domain.System); err != nil || got.Linked != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 7, 3, 2)
}

// A track that has a file keeps it: a second copy is left alone.
func TestMusicImportLeavesASecondCopyOfALinkedTrack(t *testing.T) {
	svc, s, lf, id, a := countSetup(t, "Lab Band/Spare/01 - Song m1.mp3")
	mid := albumsOf(t, s, id)[rgMid]
	if got, err := svc.LinkAlbumFolder(context.Background(), mid.ID, "Spare", domain.System); err != nil || got.Linked != 1 {
		t.Fatalf("%+v %v", got, err)
	}
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 6, 2, 3)
	if !strings.Contains(strings.Join(a.Unknown, "\n"), "Middle (2018)/01 - Song m1.mp3: the track already has a file") {
		t.Fatalf("%q", a.Unknown)
	}
}

// A found file a person dismissed stays as it is.
func TestMusicImportLeavesADismissedFile(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	ctx := context.Background()
	var v mediafiles.Version
	vid, err := mediafiles.MainVersionID(ctx, s.Read(), id)
	if err == nil {
		err = database.Get(ctx, s.Read(), "versions", vid, &v)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.recordFoundTracks(ctx, lf, v, map[string]bool{}, domain.System); err != nil {
		t.Fatal(err)
	}
	raceExec(t, s, "UPDATE files SET leftover_dismissed = 1 WHERE relative_path LIKE '%01 - Song m1.mp3'")
	adoptRest(t, svc, lf, id, a)
	countIs(t, s, a, 5, 2, 2)
}

// A deleted artist imported again holds its tracks again: they count.
func TestMusicImportOfADeletedArtistCountsItsTracks(t *testing.T) {
	svc, s, _, lf := musicService(t)
	labMusicFolder(t, lf.Path)
	ctx := context.Background()
	choice := []AdoptChoice{{Folder: "Lab Band", ID: "mbid:" + labArtist}}
	res, err := svc.Adopt(ctx, lf.ID, choice, domain.System)
	if err != nil || res[0].Episodes != 6 {
		t.Fatalf("%+v %v", res, err)
	}
	if _, err := svc.Remove(ctx, res[0].TitleID, RemoveChoice{}, true, domain.System); err != nil {
		t.Fatal(err)
	}
	res, err = svc.Adopt(ctx, lf.ID, choice, domain.System)
	if err != nil || res[0].Error != "" || res[0].Episodes != 6 || len(res[0].Unknown) != 2 {
		t.Fatalf("again %+v %v", res, err)
	}
	if n := raceString(t, s, "SELECT count(*) FROM slots WHERE file_id IS NOT NULL"); n != "6" {
		t.Fatalf("held %s", n)
	}
}

// A scan checks a path and saves it later, under the file lock: the import
// records nothing while a scan holds it.
func TestMusicImportWaitsForARunningScan(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	unlock := s.LockFiles()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	err := svc.adoptAlbums(ctx, lf, id, a, domain.System)
	unlock()
	if err == nil {
		t.Fatal("the import wrote while the file lock was held")
	}
	if n := raceString(t, s, "SELECT count(*) FROM files"); n != "0" {
		t.Fatalf("files %s", n)
	}
}

// An artist deleted with its files kept, two of them then replaced by better
// copies: the rows of the old ones must not keep the tracks.
func TestMusicImportTakesTheCopiesThatReplacedGoneFiles(t *testing.T) {
	for name, scanFirst := range map[string]bool{"import": false, "scan first": true} {
		t.Run(name, func(t *testing.T) {
			svc, s, _, lf := musicService(t)
			labMusicFolder(t, lf.Path)
			ctx := context.Background()
			choice := []AdoptChoice{{Folder: "Lab Band", ID: "mbid:" + labArtist}}
			res, err := svc.Adopt(ctx, lf.ID, choice, domain.System)
			if err != nil || res[0].Episodes != 6 {
				t.Fatalf("%+v %v", res, err)
			}
			if _, err := svc.Remove(ctx, res[0].TitleID, RemoveChoice{}, true, domain.System); err != nil {
				t.Fatal(err)
			}
			mid := filepath.Join(lf.Path, "Lab Band", "Lab Band - Middle (2018)")
			for _, n := range []string{"01 - Song m1", "02 - Song m2"} {
				if err := os.Remove(filepath.Join(mid, n+".mp3")); err != nil {
					t.Fatal(err)
				}
				writeFile(t, filepath.Join(mid, n+".flac"), "audio:"+n)
			}
			a := &MusicAdoption{FolderName: "Lab Band"}
			id, _, err := svc.AddArtist(ctx, "mbid:"+labArtist, ArtistAddOptions{LibraryFolderID: lf.ID, WhyAdded: "import", Adopt: a}, domain.System)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := svc.RefreshArtist(ctx, id, domain.System, nil); err != nil {
				t.Fatal(err)
			}
			if scanFirst {
				scanArtist(t, svc, id)
			}
			adoptRest(t, svc, lf, id, a)
			held := `SELECT count(*) FROM slots s JOIN files f ON f.id = s.file_id WHERE f.state = 'present' AND f.relative_path LIKE '%m_.flac'`
			if n := raceString(t, s, held); n != "2" || a.Adopted != 6 || a.Albums != 2 || len(a.Unknown) != 2 {
				t.Fatalf("new copies in %s tracks; said %d in %d, left %q", n, a.Adopted, a.Albums, a.Unknown)
			}
			scanArtist(t, svc, id)
			if n := raceString(t, s, held); n != "2" {
				t.Fatalf("after a scan: new copies in %s tracks", n)
			}
		})
	}
}

// A file that is gone is not counted, whatever its row says.
func TestMusicImportDoesNotCountAGoneFile(t *testing.T) {
	svc, s, lf, id, a := countSetup(t)
	scanArtist(t, svc, id)
	if err := os.Remove(filepath.Join(lf.Path, "Lab Band", "Lab Band - Middle (2018)", "02 - Song m2.mp3")); err != nil {
		t.Fatal(err)
	}
	adoptRest(t, svc, lf, id, a)
	if a.Adopted != 5 || a.Albums != 2 {
		t.Fatalf("said %d tracks in %d albums, rows %s", a.Adopted, a.Albums, raceString(t, s, "SELECT count(*) FROM slots WHERE file_id IS NOT NULL"))
	}
}
