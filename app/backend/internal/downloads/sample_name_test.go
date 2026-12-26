package downloads

import (
	"context"
	"fmt"
	"strings"
	"testing"

	domain "github.com/HolyArrs/holyarrs/app/backend/internal/core/model"
	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// A season pack that still serves an episode whose name has the word
// "sample" keeps its category; a small sample clip does not hold it.
func TestMoveReplacedPackKeptForEpisodeNamedSample(t *testing.T) {
	for _, c := range []struct {
		name, first, second string
		size                int64
		moves               int
	}{
		{"episode named sample", "Show.S01E01.mkv", "Show.S01E02.Free.Sample.mkv", 1 << 30, 0},
		{"show named sample", "The.Sample.S01E01.mkv", "The.Sample.S01E02.mkv", 1 << 30, 0},
		{"at the limit", "Show.S01E01.mkv", "Show.S01E02.Free.Sample.mkv", mediafiles.SampleBelow, 0},
		{"just under the limit", "Show.S01E01.mkv", "Show.S01E02.Free.Sample.mkv", mediafiles.SampleBelow - 1, 1},
		{"a sample clip", "Show.S01E01.mkv", "Show.S01E01.sample.mkv", 40 << 20, 1},
		{"no such word", "Show.S01E01.mkv", "Show.S01E02.mkv", 40 << 20, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, m, id, _ := replacedDownload(t, "Other/Unrelated.mkv")
			libDir := t.TempDir()
			if err := execSQL(w, fmt.Sprintf(`UPDATE library_folders SET path = '%s'`, libDir)); err != nil {
				t.Fatal(err)
			}
			var titleID int64
			if err := w.s.Read().QueryRow(`SELECT title_id FROM versions LIMIT 1`).Scan(&titleID); err != nil {
				t.Fatal(err)
			}
			show, _, _ := strings.Cut(c.first, ".S01")
			if err := execSQL(w, fmt.Sprintf(`INSERT INTO files (slot_ids, version_id, relative_path, size, added_at, origin, placed_by, role, state, created_at, created_by, updated_at, updated_by)
				SELECT '[]', id, '%s/%s', %d, '2026-01-01T00:00:00Z', 'adopted', 'hardlink', 'main', 'present', '2026-01-01T00:00:00Z', '{}', '2026-01-01T00:00:00Z', '{}' FROM versions LIMIT 1`, show, c.second, c.size)); err != nil {
				t.Fatal(err)
			}
			const first = 2 << 30
			pack := show + ".S01.1080p"
			me := newMultiMoveEngine(Job{
				ID: strings.Repeat("a", 40), Name: pack, Category: "holyarrs",
				SavePath: "/data/dl", ContentPath: "/data/dl/" + pack, Size: first + c.size,
				Files: []File{{Name: pack + "/" + c.first, Size: first}, {Name: pack + "/" + c.second, Size: c.size}},
			})
			m.Engine = func(domain.Downloader) (Engine, error) { return me, nil }
			m.Forget(w.download(t, id).DownloaderID)
			m.MoveReplacedFiles(context.Background(), []ReplacedFile{{Root: libDir, Rel: show + "/" + c.first, TitleID: titleID, Size: first}})
			if len(me.moves) != c.moves {
				t.Fatalf("moves %v, want %d", me.moves, c.moves)
			}
		})
	}
}

// Cross-seeds of a video named so still list the same files; two torrents
// that hold only a sample clip are not joined on it.
func TestMarkGroupsVideoNamedSample(t *testing.T) {
	seed := func(dir, name string, size int64) Job {
		return Job{ContentPath: "/" + dir + "/" + name, Size: size, Files: []File{{Name: dir + "/" + name, Size: size}}}
	}
	for _, c := range []struct {
		name string
		size int64
		same bool
	}{
		{"Free.Sample.2012.1080p.mkv", 2 << 30, true},
		{"free.sample.2012-sample.mkv", 20 << 20, false},
	} {
		rows := []*DownloadRow{{Protocol: "torrent", DownloaderID: 1, Hash: "a"}, {Protocol: "torrent", DownloaderID: 1, Hash: "b"}}
		markGroups(rows, func(_ int64, h string) (Job, bool) { return seed(h, c.name, c.size), true })
		if got := rows[0].Group != "" && rows[0].Group == rows[1].Group; got != c.same {
			t.Errorf("%s: grouped %v, want %v", c.name, got, c.same)
		}
	}
}
