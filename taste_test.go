package main

import (
	"math/rand"
	"testing"
	"time"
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

func TestPositiveCosineSim(t *testing.T) {
	a := map[string]float64{"elgrandetoto": 5, "stormy": 4, "bad": -2}
	b := map[string]float64{"elgrandetoto": 4, "stormy": 3, "jazz": 1}
	sim, overlap := positiveCosineSim(a, b)
	if overlap != 2 {
		t.Fatalf("expected overlap=2, got %d", overlap)
	}
	if sim < 0.95 || sim > 1.0 {
		t.Fatalf("expected high similarity, got %f", sim)
	}
}

func TestComputeCollaborativePicks_MutualFriendsAndCachePriority(t *testing.T) {
	now := time.Now().UnixMilli()
	events := []tasteEventRow{
		// Target user ("me") likes ElGrandeToto & Stormy; already played t_seen; skipped t_skip twice.
		{clientID: "me", trackID: "t_seen", title: "Seen Song", artist: "ElGrandeToto", eventType: "like", createdAt: now - 1000},
		{clientID: "me", trackID: "t_me2", title: "Stormy Track", artist: "Stormy", eventType: "like", createdAt: now - 2000},
		{clientID: "me", trackID: "t_skip", title: "Skip Track", artist: "ElGrandeToto", eventType: "skip", createdAt: now - 3000},
		{clientID: "me", trackID: "t_skip", title: "Skip Track", artist: "ElGrandeToto", eventType: "skip", createdAt: now - 4000},

		// Mutual friend ("friend1") shares ElGrandeToto & Stormy, likes t_cached (cached on VPS) & t_uncached, and completes t_seen.
		{clientID: "friend1", trackID: "t_seen", title: "Seen Song", artist: "ElGrandeToto", eventType: "complete", createdAt: now - 1000},
		{clientID: "friend1", trackID: "t_me2", title: "Stormy Track", artist: "Stormy", eventType: "like", createdAt: now - 2000},
		{clientID: "friend1", trackID: "t_uncached", title: "Uncached Gem", artist: "Mons", eventType: "like", createdAt: now - 5000},
		{clientID: "friend1", trackID: "t_cached", title: "Cached Gem", artist: "Inkonnu", eventType: "like", createdAt: now - 6000},
		{clientID: "friend1", trackID: "t_skip", title: "Skip Track", artist: "ElGrandeToto", eventType: "like", createdAt: now - 7000},

		// Unrelated user ("stranger") has zero overlap — should NOT leak into recommendations.
		{clientID: "stranger", trackID: "t_jazz", title: "Jazz Solo", artist: "Miles Davis", eventType: "like", createdAt: now - 1000},
		{clientID: "stranger", trackID: "t_jazz2", title: "Blue Note", artist: "Coltrane", eventType: "complete", createdAt: now - 2000},
	}

	res := computeCollaborativePicks(events, "me", now, func(tid string) bool {
		return tid == "t_cached"
	}, 5)

	if len(res.picks) != 2 {
		t.Fatalf("expected 2 picks (t_cached, t_uncached), got %d: %+v", len(res.picks), res.picks)
	}
	if res.picks[0].ID != "t_cached" {
		t.Fatalf("expected VPS-cached track first for 0ms playback, got %q", res.picks[0].ID)
	}
	if res.picks[1].ID != "t_uncached" {
		t.Fatalf("expected t_uncached second, got %q", res.picks[1].ID)
	}
	for _, p := range res.picks {
		if p.ID == "t_seen" || p.ID == "t_skip" || p.ID == "t_jazz" || p.ID == "t_jazz2" {
			t.Fatalf("unexpected track %q in collaborative picks", p.ID)
		}
	}
	// Radio affinity map should still score friend-endorsed t_seen for subtle radio boosting.
	if res.trackScores["t_seen"] <= 0 {
		t.Fatalf("expected trackScores to include friend-endorsed t_seen for radio boost")
	}
}

func TestSplitArtists(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"Bayadis, Inkonnu & Tchubi", []string{"Bayadis", "Inkonnu", "Tchubi"}},
		{"Drake feat. Travis Scott", []string{"Drake", "Travis Scott"}},
		{"ElGrandeToto (ft. Stormy) × Mons", []string{"ElGrandeToto", "Stormy", "Mons"}},
		{"Stormy, Stormy, Mons", []string{"Stormy", "Mons"}},
		{"Solo Artist", []string{"Solo Artist"}},
	}
	for _, tc := range cases {
		got := splitArtists(tc.in)
		if len(got) != len(tc.want) {
			t.Fatalf("splitArtists(%q) = %v, want %v", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("splitArtists(%q)[%d] = %q, want %q", tc.in, i, got[i], tc.want[i])
			}
		}
	}
}

func TestComputeCollaborativePicks_UsesFollowsAndFeaturingArtists(t *testing.T) {
	now := time.Now().UnixMilli()
	events := []tasteEventRow{
		// Friend liked a collab featuring "Stormy" and completed a new track by "Mons".
		{clientID: "friend", trackID: "t_collab", title: "Collab", artist: "Bayadis feat. Stormy", eventType: "like", createdAt: now - 1000},
		{clientID: "friend", trackID: "t_mons", title: "Mons Gem", artist: "Mons", eventType: "complete", createdAt: now - 2000},
	}
	// Target user has zero plays yet, only explicitly follows Bayadis & Stormy.
	follows := map[string][]string{
		"me": {"Bayadis", "Stormy"},
	}

	res := computeCollaborativePicks(events, "me", now, nil, 5, follows)
	if len(res.picks) != 2 {
		t.Fatalf("expected 2 picks from mutual follow+feat overlap, got %d: %+v", len(res.picks), res.picks)
	}
}

func TestDayPartForHourAndBias(t *testing.T) {
	cases := []struct {
		hour int
		want string
	}{
		{0, "late_night"},
		{4, "late_night"},
		{5, "morning"},
		{11, "morning"},
		{12, "afternoon"},
		{17, "afternoon"},
		{18, "evening"},
		{22, "evening"},
		{23, "late_night"},
	}
	for _, tc := range cases {
		if got := dayPartForHour(tc.hour); got != tc.want {
			t.Fatalf("dayPartForHour(%d) = %q, want %q", tc.hour, got, tc.want)
		}
	}

	morningMs := time.Date(2027, 1, 2, 8, 30, 0, 0, time.Local).UnixMilli()
	nightMs := time.Date(2027, 1, 2, 23, 45, 0, 0, time.Local).UnixMilli()
	if got := dayPartBias(morningMs, "morning"); got <= 1.0 {
		t.Fatalf("expected boost for matching morning vibe, got %f", got)
	}
	if got := dayPartBias(nightMs, "morning"); got != 1.0 {
		t.Fatalf("expected neutral 1.0 bias for mismatched vibe, got %f", got)
	}
}

func TestNudgeCachedTracks_SubtlePromotionWithoutMutation(t *testing.T) {
	tracks := []TasteTrack{
		{ID: "u0", Title: "Top Uncached"},
		{ID: "u1", Title: "Mid Uncached 1"},
		{ID: "c2", Title: "Cached Soon"},
		{ID: "u3", Title: "Mid Uncached 2"},
		{ID: "c4", Title: "Cached Far"},
	}
	origFirst := tracks[0].ID

	out := nudgeCachedTracks(tracks, func(tid string) bool {
		return tid == "c2" || tid == "c4"
	}, 0.25)

	if tracks[0].ID != origFirst {
		t.Fatalf("input slice was mutated")
	}
	if len(out) != len(tracks) {
		t.Fatalf("expected %d tracks, got %d", len(tracks), len(out))
	}
	// With bonus=0.25 and step=0.20, c2 moves up ahead of u1, while u0 stays #1 (1.0 > 0.85).
	if out[0].ID != "u0" {
		t.Fatalf("expected top uncached track u0 to remain #1, got %q", out[0].ID)
	}
	if out[1].ID != "c2" {
		t.Fatalf("expected cached track c2 to float up to #2, got %q", out[1].ID)
	}
}
