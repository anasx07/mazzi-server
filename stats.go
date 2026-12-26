package main

import (
	"net/http"
	"sort"
	"strings"
	"time"
)

type StatsProfile struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Role         string `json:"role"`
	BalanceBadge string `json:"balanceBadge"`
	IsAdmin      bool   `json:"isAdmin"`
}

type StatsContribution struct {
	TracksUploaded int    `json:"tracksUploaded"`
	BytesUploaded  uint64 `json:"bytesUploaded"`
	HelpedPlays    int    `json:"helpedPlays"`
}

type StatsQuota struct {
	ActiveDevices     int    `json:"activeDevices"`
	MaxDevices        int    `json:"maxDevices"`
	MonthlyBytesUsed  uint64 `json:"monthlyBytesUsed"`
	MonthlyLimitBytes uint64 `json:"monthlyLimitBytes"`
	ExpiresAt         int64  `json:"expiresAt,omitempty"`
	AllowUpload       bool   `json:"allowUpload"`
}

type StatsListening struct {
	TotalPlays    int    `json:"totalPlays"`
	TotalMs       int64  `json:"totalMs"`
	StreakDays    int    `json:"streakDays"`
	PeakHour      int    `json:"peakHour"`
	PeakLabel     string `json:"peakLabel"`
	UniqueTracks  int    `json:"uniqueTracks"`
	UniqueArtists int    `json:"uniqueArtists"`
}

type StatsTopTrack struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Artist     string `json:"artist"`
	ArtistID   string `json:"artistId,omitempty"`
	Album      string `json:"album"`
	CoverURL   string `json:"coverUrl,omitempty"`
	DurationMs int64  `json:"durationMs"`
	PlayCount  int    `json:"playCount"`
	TotalMs    int64  `json:"totalMs"`
}

type StatsTopArtist struct {
	Name      string `json:"name"`
	ArtistID  string `json:"artistId,omitempty"`
	CoverURL  string `json:"coverUrl,omitempty"`
	PlayCount int    `json:"playCount"`
	TotalMs   int64  `json:"totalMs"`
}

type StatsDailyPoint struct {
	Day       string `json:"day"`
	Plays     int    `json:"plays"`
	Minutes   int    `json:"minutes"`
	BytesDown uint64 `json:"bytesDown"`
	BytesUp   uint64 `json:"bytesUp"`
}

type StatsLeaderEntry struct {
	Name           string `json:"name"`
	TracksUploaded int    `json:"tracksUploaded"`
	HelpedPlays    int    `json:"helpedPlays"`
	IsMe           bool   `json:"isMe"`
}

type MyStatsResponse struct {
	Range         string             `json:"range"`
	Profile       StatsProfile       `json:"profile"`
	Contribution  StatsContribution  `json:"contribution"`
	Quota         StatsQuota         `json:"quota"`
	Listening     StatsListening     `json:"listening"`
	TopTracks     []StatsTopTrack    `json:"topTracks"`
	TopArtists    []StatsTopArtist   `json:"topArtists"`
	TrackPlays    map[string]int     `json:"trackPlays"`
	DailyActivity []StatsDailyPoint  `json:"dailyActivity"`
	Leaderboard   []StatsLeaderEntry `json:"leaderboard"`
}

func peakHourLabel(hour int) string {
	switch {
	case hour >= 22 || hour < 4:
		return "Night Owl"
	case hour >= 4 && hour < 10:
		return "Early Bird"
	case hour >= 10 && hour < 16:
		return "Daytime Listener"
	default:
		return "Evening Vibes"
	}
}

func computeStreakDays(days map[string]bool) int {
	if len(days) == 0 {
		return 0
	}
	now := time.Now().UTC()
	today := now.Format("2006-01-02")
	yesterday := now.AddDate(0, 0, -1).Format("2006-01-02")

	var start time.Time
	if days[today] {
		start = now
	} else if days[yesterday] {
		start = now.AddDate(0, 0, -1)
	} else {
		return 0
	}

	streak := 0
	for i := 0; i < 365; i++ {
		d := start.AddDate(0, 0, -i).Format("2006-01-02")
		if days[d] {
			streak++
		} else {
			break
		}
	}
	return streak
}

func (s *Server) handleMyStats(w http.ResponseWriter, r *http.Request) {
	rangeParam := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("range")))
	var sinceMs int64
	switch rangeParam {
	case "7d":
		sinceMs = time.Now().AddDate(0, 0, -7).UnixMilli()
	case "all":
		sinceMs = 0
	default:
		rangeParam = "30d"
		sinceMs = time.Now().AddDate(0, 0, -30).UnixMilli()
	}

	clientID := s.requestClientID(r)
	isAdmin := clientID == "admin"

	// 1. Profile, Contribution & Quota
	profile := StatsProfile{
		ID:           clientID,
		Name:         "Admin",
		Role:         "vip",
		BalanceBadge: "contributor",
		IsAdmin:      isAdmin,
	}
	var contrib StatsContribution
	quota := StatsQuota{AllowUpload: true}

	if isAdmin {
		username, _ := s.auth.Me()
		if username != "" {
			profile.Name = username
		}
		_ = s.store.db.QueryRow(`SELECT COUNT(*), COALESCE(SUM(size_bytes), 0) FROM tracks WHERE uploaded_by = 'admin'`).
			Scan(&contrib.TracksUploaded, &contrib.BytesUploaded)
		contrib.HelpedPlays = s.auth.GetClientHelpedCount("admin")
	} else if c, ok := s.auth.GetClientByID(clientID); ok {
		enriched := s.buildEnrichedClient(c)
		profile.Name = c.Name
		profile.Role = c.Role
		profile.BalanceBadge = enriched.BalanceBadge
		contrib.TracksUploaded = c.TracksUploaded
		contrib.BytesUploaded = c.BytesUploaded
		contrib.HelpedPlays = enriched.HelpedPlays
		quota.ActiveDevices = enriched.ActiveDevices
		quota.MaxDevices = c.MaxDevices
		quota.MonthlyBytesUsed = enriched.MonthlyBytesUsed
		quota.MonthlyLimitBytes = c.MonthlyLimitBytes
		quota.ExpiresAt = c.ExpiresAt
		quota.AllowUpload = c.AllowUpload
	}

	// 2. Listening aggregation from taste_events (filtered by range)
	rows, err := s.taste.db.Query(`
		SELECT track_id, title, artist, artist_id, album, cover_url, duration_ms, created_at
		FROM taste_events
		WHERE client_id = ? AND event_type = 'play' AND created_at >= ?
		ORDER BY created_at DESC`,
		clientID, sinceMs,
	)

	trackAgg := make(map[string]*StatsTopTrack)
	artistAgg := make(map[string]*StatsTopArtist)
	trackPlays := make(map[string]int)
	hourCounts := make([]int, 24)
	dayPlays := make(map[string]int)
	dayMs := make(map[string]int64)
	totalPlays := 0
	var totalMs int64

	if err == nil {
		defer rows.Close()
		for rows.Next() {
			var tid, title, artist, artistID, album, cover string
			var durMs, createdAt int64
			if err := rows.Scan(&tid, &title, &artist, &artistID, &album, &cover, &durMs, &createdAt); err != nil {
				continue
			}
			totalPlays++
			estMs := durMs
			if estMs <= 0 {
				estMs = 195_000 // ~3m15s fallback if missing
			}
			totalMs += estMs
			trackPlays[tid]++

			t := time.UnixMilli(createdAt).UTC()
			hourCounts[t.Hour()]++
			ymd := t.Format("2006-01-02")
			dayPlays[ymd]++
			dayMs[ymd] += estMs

			ta, ok := trackAgg[tid]
			if !ok {
				ta = &StatsTopTrack{
					ID:         tid,
					Title:      title,
					Artist:     artist,
					ArtistID:   artistID,
					Album:      album,
					CoverURL:   cover,
					DurationMs: durMs,
				}
				trackAgg[tid] = ta
			}
			ta.PlayCount++
			ta.TotalMs += estMs
			if ta.CoverURL == "" && cover != "" {
				ta.CoverURL = cover
			}
			if ta.ArtistID == "" && artistID != "" {
				ta.ArtistID = artistID
			}

			primary := primaryArtistName(artist)
			if primary != "" {
				akey := strings.ToLower(primary)
				aa, ok := artistAgg[akey]
				if !ok {
					aa = &StatsTopArtist{
						Name:     primary,
						ArtistID: artistID,
						CoverURL: cover,
					}
					artistAgg[akey] = aa
				}
				aa.PlayCount++
				aa.TotalMs += estMs
				if aa.ArtistID == "" && artistID != "" {
					aa.ArtistID = artistID
				}
				if aa.CoverURL == "" && cover != "" {
					aa.CoverURL = cover
				}
			}
		}
	}

	// Streak uses all-time play days (last 365 days) so range=7d doesn't cap streak
	allDays := make(map[string]bool)
	streakCutoff := time.Now().AddDate(0, 0, -365).UnixMilli()
	if sRows, err := s.taste.db.Query(`
		SELECT created_at FROM taste_events
		WHERE client_id = ? AND event_type = 'play' AND created_at >= ?`,
		clientID, streakCutoff,
	); err == nil {
		defer sRows.Close()
		for sRows.Next() {
			var ts int64
			if err := sRows.Scan(&ts); err == nil {
				allDays[time.UnixMilli(ts).UTC().Format("2006-01-02")] = true
			}
		}
	}

	peakHour := -1
	peakMax := 0
	for h, cnt := range hourCounts {
		if cnt > peakMax {
			peakMax = cnt
			peakHour = h
		}
	}
	pLabel := "Just Getting Started"
	if peakHour >= 0 {
		pLabel = peakHourLabel(peakHour)
	}

	topTracks := make([]StatsTopTrack, 0, len(trackAgg))
	for _, t := range trackAgg {
		topTracks = append(topTracks, *t)
	}
	sort.Slice(topTracks, func(i, j int) bool {
		if topTracks[i].PlayCount != topTracks[j].PlayCount {
			return topTracks[i].PlayCount > topTracks[j].PlayCount
		}
		return topTracks[i].TotalMs > topTracks[j].TotalMs
	})
	if len(topTracks) > 10 {
		topTracks = topTracks[:10]
	}

	topArtists := make([]StatsTopArtist, 0, len(artistAgg))
	for _, a := range artistAgg {
		topArtists = append(topArtists, *a)
	}
	sort.Slice(topArtists, func(i, j int) bool {
		if topArtists[i].PlayCount != topArtists[j].PlayCount {
			return topArtists[i].PlayCount > topArtists[j].PlayCount
		}
		return topArtists[i].TotalMs > topArtists[j].TotalMs
	})
	if len(topArtists) > 10 {
		topArtists = topArtists[:10]
	}

	// 3. 14-day activity series
	dailyTraffic := make(map[string]ClientDailyStat)
	if !isAdmin {
		for _, st := range s.auth.GetClientDailyStats(clientID, 14) {
			dailyTraffic[st.Day] = st
		}
	}
	daily := make([]StatsDailyPoint, 0, 14)
	nowUTC := time.Now().UTC()
	for i := 13; i >= 0; i-- {
		d := nowUTC.AddDate(0, 0, -i).Format("2006-01-02")
		tr := dailyTraffic[d]
		daily = append(daily, StatsDailyPoint{
			Day:       d,
			Plays:     dayPlays[d],
			Minutes:   int(dayMs[d] / 60_000),
			BytesDown: tr.BytesDown,
			BytesUp:   tr.BytesUp,
		})
	}

	// 4. Privacy-safe Top 3 Community Contributors (uploads only)
	clients := s.auth.ListClients()
	board := make([]StatsLeaderEntry, 0, len(clients))
	for _, c := range clients {
		if c.TracksUploaded <= 0 {
			continue
		}
		board = append(board, StatsLeaderEntry{
			Name:           c.Name,
			TracksUploaded: c.TracksUploaded,
			HelpedPlays:    s.auth.GetClientHelpedCount(c.ID),
			IsMe:           c.ID == clientID,
		})
	}
	sort.Slice(board, func(i, j int) bool {
		if board[i].TracksUploaded != board[j].TracksUploaded {
			return board[i].TracksUploaded > board[j].TracksUploaded
		}
		return board[i].HelpedPlays > board[j].HelpedPlays
	})
	if len(board) > 3 {
		board = board[:3]
	}

	writeJSON(w, http.StatusOK, MyStatsResponse{
		Range:        rangeParam,
		Profile:      profile,
		Contribution: contrib,
		Quota:        quota,
		Listening: StatsListening{
			TotalPlays:    totalPlays,
			TotalMs:       totalMs,
			StreakDays:    computeStreakDays(allDays),
			PeakHour:      peakHour,
			PeakLabel:     pLabel,
			UniqueTracks:  len(trackAgg),
			UniqueArtists: len(artistAgg),
		},
		TopTracks:     topTracks,
		TopArtists:    topArtists,
		TrackPlays:    trackPlays,
		DailyActivity: daily,
		Leaderboard:   board,
	})
}
