package main

import "testing"

func TestScoreYouTubeCandidate_RejectsReactionOverOfficialTrack(t *testing.T) {
	official := ytSearchEntry{
		ID:        "official123",
		Title:     "MONS - Van helsing (Prod. Nega)",
		Channel:   "MONS",
		Duration:  121,
		ViewCount: 1_400_000,
	}
	reaction := ytSearchEntry{
		ID:        "react999",
		Title:     "Hamritox Reacts MONS - Van helsing",
		Channel:   "Hamritox Clips",
		Duration:  176,
		ViewCount: 28_000,
	}

	sOfficial := scoreYouTubeCandidate(official, "Mons", "Van Helsing", 121)
	sReaction := scoreYouTubeCandidate(reaction, "Mons", "Van Helsing", 121)

	if sOfficial <= sReaction {
		t.Fatalf("expected official (%d) to beat reaction (%d)", sOfficial, sReaction)
	}
	if sOfficial-sReaction < 100 {
		t.Fatalf("expected large margin between official (%d) and reaction (%d)", sOfficial, sReaction)
	}
}

func TestScoreYouTubeCandidate_BidirectionalSlowed(t *testing.T) {
	slowedCand := ytSearchEntry{
		ID:        "slow1",
		Title:     "QMIIR, SALIMA CHICA - TIKI TIKI (Slowed)",
		Channel:   "QMIIR - Topic",
		Duration:  121,
		ViewCount: 500_000,
	}
	normalCand := ytSearchEntry{
		ID:        "norm1",
		Title:     "QMIIR, SALIMA CHICA - TIKI TIKI",
		Channel:   "QMIIR - Topic",
		Duration:  121,
		ViewCount: 800_000,
	}

	// Asking for Slowed MUST prefer Slowed.
	wantSlow := scoreYouTubeCandidate(slowedCand, "QMIIR", "TIKI TIKI (Slowed)", 121)
	wantSlowWrong := scoreYouTubeCandidate(normalCand, "QMIIR", "TIKI TIKI (Slowed)", 121)
	if wantSlow <= wantSlowWrong {
		t.Fatalf("expected slowed (%d) to beat normal (%d) when requesting Slowed", wantSlow, wantSlowWrong)
	}

	// Asking for Normal MUST prefer Normal (and penalize Slowed).
	wantNorm := scoreYouTubeCandidate(normalCand, "QMIIR", "TIKI TIKI", 121)
	wantNormWrong := scoreYouTubeCandidate(slowedCand, "QMIIR", "TIKI TIKI", 121)
	if wantNorm <= wantNormWrong {
		t.Fatalf("expected normal (%d) to beat slowed (%d) when requesting Normal", wantNorm, wantNormWrong)
	}
}

func TestScoreYouTubeCandidate_PrefersTopicAndExactDuration(t *testing.T) {
	topic := ytSearchEntry{
		ID:        "t1",
		Title:     "Track Name",
		Channel:   "Artist Name - Topic",
		Duration:  180,
		ViewCount: 100_000,
	}
	reupload := ytSearchEntry{
		ID:        "r1",
		Title:     "Track Name",
		Channel:   "Random Reupload",
		Duration:  235,
		ViewCount: 500_000,
	}

	if scoreYouTubeCandidate(topic, "Artist Name", "Track Name", 181) <=
		scoreYouTubeCandidate(reupload, "Artist Name", "Track Name", 181) {
		t.Fatalf("expected Topic + exact duration candidate to outrank mismatched reupload")
	}
}

func TestScoreYouTubeCandidate_RejectsDifferentSongSameArtistTopic(t *testing.T) {
	rightSong := ytSearchEntry{
		ID:        "kan1",
		Title:     "Fat Mizzo - Kan Drik (Official Music Video)",
		Channel:   "Fat Mizzo",
		Duration:  205,
		ViewCount: 2_500_000,
	}
	wrongSong := ytSearchEntry{
		ID:        "kurt1",
		Title:     "KURT",
		Channel:   "Fat Mizzo - Topic",
		Duration:  189,
		ViewCount: 1_000_000,
	}

	sRight := scoreYouTubeCandidate(rightSong, "Fat Mizzo", "Kan Drik", 188)
	sWrong := scoreYouTubeCandidate(wrongSong, "Fat Mizzo", "Kan Drik", 188)
	if sRight <= sWrong+50 {
		t.Fatalf("expected Kan Drik (%d) >> KURT (%d)", sRight, sWrong)
	}
}

func TestNeedsOfficialAudioFallback(t *testing.T) {
	if !needsOfficialAudioFallback(40, 282, 188) {
		t.Fatalf("expected fallback when top match is 4:42 MV for 3:08 studio track")
	}
	if needsOfficialAudioFallback(120, 190, 188) {
		t.Fatalf("must not run fallback when top match duration is within 15s")
	}
	if !needsOfficialAudioFallback(-20, 188, 188) {
		t.Fatalf("expected fallback when top match score is negative")
	}
	if needsOfficialAudioFallback(40, 282, 0) {
		t.Fatalf("must not run fallback when target duration is unknown")
	}
}

func TestContainsWholePhrase(t *testing.T) {
	norm := normalizeMatchText("MONS - Van Helsing (Slowed + Reverb)")
	if !containsWholePhrase(norm, "slowed") {
		t.Fatalf("expected to match whole word 'slowed'")
	}
	if containsWholePhrase(norm, "slow") {
		t.Fatalf("must not partial-match 'slow' inside 'slowed'")
	}
	if containsWholePhrase(norm, "react") {
		t.Fatalf("must not match absent word 'react'")
	}
}
