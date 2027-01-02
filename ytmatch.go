package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

type ytSearchEntry struct {
	ID         string  `json:"id"`
	Title      string  `json:"title"`
	Channel    string  `json:"channel"`
	Uploader   string  `json:"uploader"`
	Duration   float64 `json:"duration"`
	ViewCount  float64 `json:"view_count"`
	WebpageURL string  `json:"webpage_url"`
	URL        string  `json:"url"`
}

type ytSearchDump struct {
	Entries []ytSearchEntry `json:"entries"`
}

var ytVariantKeywords = []string{
	"slowed", "reverb", "sped up", "speed up", "nightcore", "8d",
	"remix", "live", "acoustic", "instrumental", "cover",
	"mashup", "acapella", "a capella", "bass boosted", "chopped",
}

var ytJunkKeywords = []string{
	"react", "reacts", "reaction", "reactions", "review", "breakdown",
	"interview", "podcast", "trailer", "full movie", "movie clip",
	"scene", "clips", "tutorial", "type beat", "karaoke",
}

func normalizeMatchText(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	lastSpace := true
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			lastSpace = false
		} else if !lastSpace {
			b.WriteByte(' ')
			lastSpace = true
		}
	}
	return strings.TrimSpace(b.String())
}

func containsWholePhrase(normHaystack, phrase string) bool {
	np := normalizeMatchText(phrase)
	if np == "" {
		return false
	}
	h := " " + normHaystack + " "
	return strings.Contains(h, " "+np+" ")
}

func matchTokens(s string) []string {
	norm := normalizeMatchText(s)
	if norm == "" {
		return nil
	}
	parts := strings.Fields(norm)
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if len(p) >= 2 {
			out = append(out, p)
		}
	}
	return out
}

func ytPrimaryArtist(artist string) string {
	for _, sep := range []string{",", "&", " feat.", " feat ", " ft.", " ft ", " x "} {
		if idx := strings.Index(strings.ToLower(artist), sep); idx > 0 {
			return strings.TrimSpace(artist[:idx])
		}
	}
	return strings.TrimSpace(artist)
}

func scoreYouTubeCandidate(entry ytSearchEntry, artist, title string, targetDurationSec int) int {
	score := 0
	candChannel := strings.TrimSpace(entry.Channel)
	if candChannel == "" {
		candChannel = strings.TrimSpace(entry.Uploader)
	}
	normTitle := normalizeMatchText(entry.Title)
	normChannel := normalizeMatchText(candChannel)
	normCombined := strings.TrimSpace(normTitle + " " + normChannel)
	normMeta := normalizeMatchText(artist + " " + title)
	normPrimaryArtist := normalizeMatchText(ytPrimaryArtist(artist))
	chanLower := strings.ToLower(candChannel)

	// 1. Bidirectional variant keywords (e.g. "slowed", "remix", "live")
	for _, kw := range ytVariantKeywords {
		inMeta := containsWholePhrase(normMeta, kw)
		inCand := containsWholePhrase(normTitle, kw)
		if inMeta && inCand {
			score += 25
		} else if inMeta && !inCand {
			score -= 25
		} else if !inMeta && inCand {
			score -= 60
		}
	}

	// 2. Context-aware non-music / junk keywords (e.g. "reacts", "reaction", "clips")
	for _, kw := range ytJunkKeywords {
		if containsWholePhrase(normCombined, kw) && !containsWholePhrase(normMeta, kw) {
			score -= 100
		}
	}

	// 3. Duration similarity (strongest signal when Deezer duration is known)
	if targetDurationSec > 10 && entry.Duration > 0 {
		diff := math.Abs(entry.Duration - float64(targetDurationSec))
		switch {
		case diff <= 3:
			score += 60
		case diff <= 8:
			score += 38
		case diff <= 15:
			score += 18
		case diff <= 25:
			score += 0
		case diff <= 40:
			score -= 25
		default:
			score -= 60
		}
		if entry.Duration > float64(targetDurationSec)*2 && entry.Duration > 480 {
			score -= 80
		}
	}

	// 4. Official / Topic / artist channel bonuses
	if strings.HasSuffix(chanLower, "- topic") {
		score += 50
	} else if strings.Contains(chanLower, "vevo") {
		score += 35
	} else if normPrimaryArtist != "" && (normChannel == normPrimaryArtist || strings.Contains(normChannel, normPrimaryArtist)) {
		score += 30
	}

	if containsWholePhrase(normTitle, "official audio") ||
		containsWholePhrase(normTitle, "official video") ||
		containsWholePhrase(normTitle, "official music video") ||
		containsWholePhrase(normTitle, "lyrics") {
		score += 12
	}

	// 5. Artist & title token matching
	if normPrimaryArtist != "" {
		if containsWholePhrase(normTitle, normPrimaryArtist) || containsWholePhrase(normChannel, normPrimaryArtist) {
			score += 25
		} else {
			score -= 35
		}
	}

	normReqTitle := normalizeMatchText(title)
	tTokens := matchTokens(title)
	if len(tTokens) > 0 {
		matched := 0
		for _, tok := range tTokens {
			if containsWholePhrase(normTitle, tok) {
				matched++
			}
		}
		if matched == 0 {
			// Different song by the same artist (even on a "- Topic" channel with matching duration)
			// must never outrank an actual title match.
			score -= 100
		} else {
			score += (matched * 35) / len(tTokens)
			if matched*2 < len(tTokens) {
				score -= 35
			}
			if normReqTitle != "" && containsWholePhrase(normTitle, normReqTitle) {
				score += 20
			}
		}
	}

	// 6. View count tie-breaker (0..15)
	if entry.ViewCount > 0 {
		bonus := int(math.Log10(entry.ViewCount+1) * 2.5)
		if bonus > 15 {
			bonus = 15
		}
		score += bonus
	}

	return score
}

func needsOfficialAudioFallback(bestScore int, bestDuration float64, targetDurationSec int) bool {
	if targetDurationSec <= 10 {
		return false
	}
	if bestScore < 0 || bestDuration <= 0 {
		return true
	}
	return math.Abs(bestDuration-float64(targetDurationSec)) > 15
}

func runYtSearch(tools ToolStatus, queryText string, count int, timeout time.Duration, artist, title string, targetDurationSec int) (bestURL string, bestScore int, bestDuration float64) {
	bestScore = math.MinInt32
	target := fmt.Sprintf("ytsearch%d:%s", count, queryText)

	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	args := append([]string{}, tools.YtDlpPrefixArgs...)
	args = append(args,
		target,
		"--flat-playlist",
		"--dump-single-json",
		"--no-warnings",
		"--encoding", "utf-8",
	)
	cmd := exec.CommandContext(ctx, tools.YtDlpProgram, args...)
	cmd.Env = append(os.Environ(), "PYTHONUTF8", "1", "PYTHONIOENCODING", "utf-8")
	out, err := cmd.Output()
	if err != nil || len(out) == 0 {
		return "", bestScore, 0
	}

	var dump ytSearchDump
	if err := json.Unmarshal(out, &dump); err != nil || len(dump.Entries) == 0 {
		return "", bestScore, 0
	}

	for _, entry := range dump.Entries {
		id := strings.TrimSpace(entry.ID)
		if id == "" && strings.TrimSpace(entry.WebpageURL) == "" {
			continue
		}
		s := scoreYouTubeCandidate(entry, artist, title, targetDurationSec)
		if s > bestScore {
			bestScore = s
			bestDuration = entry.Duration
			if strings.HasPrefix(entry.WebpageURL, "https://") {
				bestURL = entry.WebpageURL
			} else if id != "" {
				bestURL = "https://www.youtube.com/watch?v=" + id
			}
		}
	}
	return bestURL, bestScore, bestDuration
}

func resolveBestYouTubeURL(tools ToolStatus, artist, title string, targetDurationSec int) (string, bool) {
	queryText := strings.TrimSpace(artist + " - " + title)
	if queryText == "-" || queryText == "" {
		return "", false
	}

	bestURL, bestScore, bestDur := runYtSearch(tools, queryText, 8, 20*time.Second, artist, title, targetDurationSec)

	// If initial search only found a long music video (intro) or poor match,
	// run a quick fallback search for "{artist} - {title} official audio".
	if bestURL == "" || needsOfficialAudioFallback(bestScore, bestDur, targetDurationSec) {
		fallbackQuery := strings.TrimSpace(artist + " - " + title + " official audio")
		altURL, altScore, _ := runYtSearch(tools, fallbackQuery, 6, 12*time.Second, artist, title, targetDurationSec)
		if altURL != "" && (bestURL == "" || altScore > bestScore) {
			bestURL = altURL
		}
	}

	if bestURL == "" {
		return "", false
	}
	return bestURL, true
}
