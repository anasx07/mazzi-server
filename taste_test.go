package main

import "testing"

func TestDiversifyTracks_PreventsConsecutiveSameArtistAndCapsPerArtist(t *testing.T) {
	candidates := []TasteTrack{
		{ID: "1", Title: "A1", Artist: "ElGrandeToto"},
		{ID: "2", Title: "A2", Artist: "ElGrandeToto"},
		{ID: "3", Title: "A3", Artist: "ElGrandeToto"},
		{ID: "4", Title: "B1", Artist: "Stormy"},
		{ID: "5", Title: "C1", Artist: "Mons"},
		{ID: "6", Title: "B2", Artist: "Stormy, TIF"},
	}

	out := diversifyTracks(candidates, 5, diversityOptions{
		maxPerArtist: 2,
	})
	if len(out) != 5 {
		t.Fatalf("expected 5 tracks, got %d", len(out))
	}

	counts := make(map[string]int)
	for i, tr := range out {
		a := primaryArtistName(tr.Artist)
		counts[a]++
		if counts[a] > 2 {
			t.Fatalf("artist %q exceeded maxPerArtist=2 (%d)", a, counts[a])
		}
		if i > 0 && primaryArtistName(out[i-1].Artist) == a {
			t.Fatalf("consecutive same artist %q at indices %d and %d", a, i-1, i)
		}
	}
}

func TestDiversifyTracks_DemotesCooldownAndDropsSkipped(t *testing.T) {
	candidates := []TasteTrack{
		{ID: "recent1", Title: "Old Hit", Artist: "Artist A"},
		{ID: "skip1", Title: "Skipped", Artist: "Artist B"},
		{ID: "fresh1", Title: "Fresh 1", Artist: "Artist C"},
		{ID: "fresh2", Title: "Fresh 2", Artist: "Artist D"},
	}

	out := diversifyTracks(candidates, 3, diversityOptions{
		recentCooldown: map[string]bool{"recent1": true},
		skipCounts:     map[string]int{"skip1": 2},
		maxPerArtist:   2,
	})
	if len(out) != 3 {
		t.Fatalf("expected 3 tracks, got %d", len(out))
	}
	if out[0].ID != "fresh1" || out[1].ID != "fresh2" {
		t.Fatalf("expected fresh tracks first, got %v, %v", out[0].ID, out[1].ID)
	}
	if out[2].ID != "recent1" {
		t.Fatalf("expected cooldown track last as fallback, got %v", out[2].ID)
	}
	for _, tr := range out {
		if tr.ID == "skip1" {
			t.Fatalf("skipped track must be excluded")
		}
	}
}
