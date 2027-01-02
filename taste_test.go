package main

import (
	"math/rand"
	"testing"
)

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

func TestWeightedShuffleTracks_PreservesAllWithoutMutation(t *testing.T) {
	candidates := []TasteTrack{
		{ID: "t1", Title: "One", Artist: "A"},
		{ID: "t2", Title: "Two", Artist: "B"},
		{ID: "t3", Title: "Three", Artist: "C"},
		{ID: "t4", Title: "Four", Artist: "D"},
		{ID: "t5", Title: "Five", Artist: "E"},
	}
	origFirst := candidates[0].ID

	rng := rand.New(rand.NewSource(42))
	out := weightedShuffleTracks(candidates, func(idx int, _ TasteTrack) float64 {
		return 1.0 + float64(idx)*0.2
	}, rng)

	if len(out) != len(candidates) {
		t.Fatalf("expected %d tracks, got %d", len(candidates), len(out))
	}
	if candidates[0].ID != origFirst {
		t.Fatalf("input slice was mutated")
	}
	seen := make(map[string]bool, len(out))
	for _, tr := range out {
		if seen[tr.ID] {
			t.Fatalf("duplicate track ID %q in shuffled output", tr.ID)
		}
		seen[tr.ID] = true
	}
}

func TestWeightedShuffleTracks_FavorsHigherWeightsAndVariesOrder(t *testing.T) {
	candidates := []TasteTrack{
		{ID: "low1", Title: "L1", Artist: "A"},
		{ID: "low2", Title: "L2", Artist: "B"},
		{ID: "low3", Title: "L3", Artist: "C"},
		{ID: "low4", Title: "L4", Artist: "D"},
		{ID: "high", Title: "H", Artist: "E"},
	}

	highWins := 0
	orderings := make(map[string]bool)
	for seed := int64(1); seed <= 200; seed++ {
		rng := rand.New(rand.NewSource(seed))
		out := weightedShuffleTracks(candidates, func(_ int, tr TasteTrack) float64 {
			if tr.ID == "high" {
				return 4.0
			}
			return 0.5
		}, rng)
		if out[0].ID == "high" {
			highWins++
		}
		sig := ""
		for _, tr := range out {
			sig += tr.ID + ","
		}
		orderings[sig] = true
	}

	if highWins < 100 {
		t.Fatalf("expected high-weight track to lead >=100/200 runs, got %d", highWins)
	}
	if len(orderings) < 10 {
		t.Fatalf("expected varied sequences across seeds, got only %d unique orders", len(orderings))
	}
}
