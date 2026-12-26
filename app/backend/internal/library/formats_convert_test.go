package library

import (
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/HolyArrs/holyarrs/app/backend/internal/mediafiles"
)

// TestConvertFormat: an import takes language, release type, edition and
// year tests by meaning; TRaSH sync keeps skipping them; a kind that
// cannot be taken skips the whole format.
func TestConvertFormat(t *testing.T) {
	more := ConvertOptions{MoreKinds: true}
	cases := []struct {
		app   string
		in    FormatSpec
		opt   ConvertOptions
		kind  string
		value string
		skip  string
	}{
		{"sonarr", FormatSpec{Implementation: "LanguageSpecification", Language: "de"}, more, "language", "de", ""},
		{"sonarr", FormatSpec{Implementation: "LanguageSpecification", Language: "en", Except: true}, more, "language", "!en", ""},
		{"radarr", FormatSpec{Implementation: "LanguageSpecification", Language: "any", Except: true}, more, "", "", "language"},
		{"sonarr", FormatSpec{Implementation: "LanguageSpecification", Language: ""}, more, "", "", "language"},
		{"sonarr", FormatSpec{Implementation: "LanguageSpecification", Language: "de"}, ConvertOptions{}, "", "", "language"},
		{"sonarr", FormatSpec{Implementation: "ReleaseTypeSpecification", Value: "3"}, more, "release_type", "season_pack", ""},
		{"radarr", FormatSpec{Implementation: "ReleaseTypeSpecification", Value: "3"}, more, "", "", "release type"},
		{"radarr", FormatSpec{Implementation: "EditionSpecification", Value: `\bIMAX\b`}, more, "edition", `\bIMAX\b`, ""},
		{"radarr", FormatSpec{Implementation: "YearSpecification", Min: 1990, Max: 1999}, more, "year", "1990-1999", ""},
		{"radarr", FormatSpec{Implementation: "YearSpecification", Min: 2000, Max: 1999}, more, "", "", "year"},
		{"radarr", FormatSpec{Implementation: "QualityModifierSpecification", Value: "5"}, more, "modifier", "remux", ""},
		{"radarr", FormatSpec{Implementation: "QualityModifierSpecification", Value: "3"}, more, "", "", "quality modifier"},
		{"sonarr", FormatSpec{Implementation: "IndexerFlagSpecification", Value: "1"}, more, "", "", "indexer flag"},
		{"sonarr", FormatSpec{Implementation: "ReleaseTitleSpecification", Value: strings.Repeat("a", 1001)}, more, "", "", "a 1001-byte release title pattern (the limit is 1000)"},
	}
	for _, c := range cases {
		specs, skipped := ConvertFormat(c.app, []FormatSpec{c.in}, c.opt)
		if c.skip != "" {
			if len(skipped) != 1 || skipped[0] != c.skip || len(specs) != 0 {
				t.Errorf("%s %+v: specs %+v skipped %v, want skipped %s", c.app, c.in, specs, skipped, c.skip)
			}
			continue
		}
		if len(skipped) != 0 || len(specs) != 1 || specs[0].Kind != c.kind || specs[0].Value != c.value {
			t.Errorf("%s %+v: specs %+v skipped %v, want %s=%s", c.app, c.in, specs, skipped, c.kind, c.value)
		}
	}
	over := mediafiles.SpecMaxTests + 1
	want := "more than " + strconv.Itoa(mediafiles.SpecMaxTests) + " tests"
	if _, skipped := ConvertFormat("sonarr", make([]FormatSpec, over), more); len(skipped) != 1 || skipped[0] != want {
		t.Errorf("%d tests: skipped %v, want [%s]", over, skipped, want)
	}
}

// TestConvertBigGroupList: TRaSH's largest formats, Anime LQ Groups (137
// group tests) and Radarr's LQ (101), are taken whole, for an import and
// for TRaSH sync alike.
func TestConvertBigGroupList(t *testing.T) {
	for _, n := range []int{101, 137} {
		in := make([]FormatSpec, n)
		for i := range in {
			in[i] = FormatSpec{Name: "Group " + strconv.Itoa(i), Implementation: "ReleaseGroupSpecification", Value: "^(LQGRP" + strconv.Itoa(i) + ")$"}
		}
		for _, opt := range []ConvertOptions{{MoreKinds: true}, {}} {
			specs, skipped := ConvertFormat("radarr", in, opt)
			if len(skipped) != 0 || len(specs) != n {
				t.Errorf("%d group tests (%+v): %d specs, skipped %v", n, opt, len(specs), skipped)
			}
		}
	}
}

// TestConvertPatternLimits: for TRaSH sync and for an import alike, a
// release group pattern may hold 2000 bytes and the others 1000, and a
// format left out for a long pattern says its length and the limit (the
// longest one of each kind).
func TestConvertPatternLimits(t *testing.T) {
	test := func(impl string, n int) FormatSpec {
		return FormatSpec{Implementation: impl, Value: strings.Repeat("a", n)}
	}
	const group, title, edition = "ReleaseGroupSpecification", "ReleaseTitleSpecification", "EditionSpecification"
	cases := []struct {
		in   []FormatSpec
		want []string
	}{
		{[]FormatSpec{test(group, 1000)}, nil},
		{[]FormatSpec{test(group, 1001)}, nil},
		{[]FormatSpec{test(group, 2000)}, nil},
		{[]FormatSpec{test(group, 2001)}, []string{"a 2001-byte release group pattern (the limit is 2000)"}},
		{[]FormatSpec{test(title, 1000)}, nil},
		{[]FormatSpec{test(title, 1001)}, []string{"a 1001-byte release title pattern (the limit is 1000)"}},
		{[]FormatSpec{test(title, 2000)}, []string{"a 2000-byte release title pattern (the limit is 1000)"}},
		{[]FormatSpec{test(title, 2001)}, []string{"a 2001-byte release title pattern (the limit is 1000)"}},
		// A long group list beside title tests.
		{[]FormatSpec{test(group, 1107), test(group, 1067), test(title, 4)}, nil},
		{[]FormatSpec{test(group, 2000), test(title, 1001)}, []string{"a 1001-byte release title pattern (the limit is 1000)"}},
		{[]FormatSpec{test(group, 2500), test(group, 2100), test(title, 1200)}, []string{
			"a 1200-byte release title pattern (the limit is 1000)", "a 2500-byte release group pattern (the limit is 2000)"}},
	}
	for _, opt := range []ConvertOptions{{MoreKinds: true}, {}} {
		for i, c := range cases {
			specs, skipped := ConvertFormat("radarr", c.in, opt)
			if !slices.Equal(skipped, c.want) || c.want == nil && len(specs) != len(c.in) {
				t.Errorf("case %d (%+v): %d specs, skipped %q, want %q", i, opt, len(specs), skipped, c.want)
			}
		}
	}
	// An edition is taken by an import only.
	for _, n := range []int{1000, 1001, 2000, 2001} {
		var want []string
		if n > 1000 {
			want = []string{"a " + strconv.Itoa(n) + "-byte edition pattern (the limit is 1000)"}
		}
		if _, skipped := ConvertFormat("radarr", []FormatSpec{test(edition, n)}, ConvertOptions{MoreKinds: true}); !slices.Equal(skipped, want) {
			t.Errorf("edition of %d bytes: skipped %q, want %q", n, skipped, want)
		}
	}
}

// TestTrashTakesLongGroupPattern: TRaSH sync reads its pattern values from
// JSON and takes a 2000-byte group pattern.
func TestTrashTakesLongGroupPattern(t *testing.T) {
	for n, taken := range map[int]bool{2000: true, 2001: false} {
		s := TrashSpec{Implementation: "ReleaseGroupSpecification"}
		s.Fields.Value = []byte(strconv.Quote(strings.Repeat("a", n)))
		specs, kinds := trashConvert("radarr", []TrashSpec{s})
		if (len(specs) == 1 && len(kinds) == 0) != taken {
			t.Errorf("%d bytes: %d specs, skipped %q", n, len(specs), kinds)
		}
	}
}
