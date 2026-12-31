package match

import (
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

var (
	trailingYearRe = regexp.MustCompile(`\s*\((19|20)\d{2}\)\s*$`)
	yearTokenRe    = regexp.MustCompile(`\b((?:19|20)\d{2})\b`)
)

// LibraryTitle holds the subset of a HolyArrs title needed for guide matching.
type LibraryTitle struct {
	ID   int64  `json:"id"`
	Kind string `json:"kind"` // "movie" or "show"
	Name string `json:"name"`
	Year int    `json:"year"`
}

// MatchedAiring is a filtered, classified airing ready for cards and the UI.
type MatchedAiring struct {
	Ref           string `json:"ref"`
	Source        string `json:"source"`
	SourceBadge   string `json:"source_badge"`
	Channel       string `json:"channel"`
	Time          int64  `json:"time"`
	Duration      int64  `json:"duration"`
	Title         string `json:"title"`
	EventTitle    string `json:"event_title,omitempty"`
	EpisodeTitle  string `json:"episode_title,omitempty"`
	SeriesID      string `json:"series_id,omitempty"`
	ProgramID     string `json:"program_id,omitempty"`
	SeasonNumber  int    `json:"season_number,omitempty"`
	EpisodeNumber int    `json:"episode_number,omitempty"`
	ReleaseYear   int    `json:"release_year,omitempty"`
	Category      string `json:"category"`
	Confidence    string `json:"confidence"` // "high" or "ambiguous"
	Reason        string `json:"reason,omitempty"`
	Scheduled     bool   `json:"scheduled,omitempty"`
	QualityLabel  string `json:"quality_label,omitempty"`
	LikelyUpgrade bool   `json:"likely_upgrade,omitempty"`
}

// CandidateGroup represents one distinct SeriesID/title match option.
type CandidateGroup struct {
	SeriesID    string `json:"series_id"`
	Title       string `json:"title"`
	Year        int    `json:"year,omitempty"`
	SourceBadge string `json:"source_badge"`
	Count       int    `json:"count"`
}

// MatchResult summarizes Channels DVR matches for a single HolyArrs title.
type MatchResult struct {
	Title        LibraryTitle     `json:"title"`
	Ambiguous    bool             `json:"ambiguous"`
	MatchedJobs  []channels.Job   `json:"matched_jobs"`
	MatchedRules []channels.Rule  `json:"matched_rules"`
	Candidates   []CandidateGroup `json:"candidates"`
	Airings      []MatchedAiring  `json:"airings"`
}

// NormalizeTitle strips trailing "(YYYY)", punctuation, and extra spaces.
func NormalizeTitle(s string) string {
	s = trailingYearRe.ReplaceAllString(strings.TrimSpace(s), "")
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

// AiringYear returns the best known release year for an airing.
func AiringYear(a channels.Airing) int {
	if a.ReleaseYear >= 1900 && a.ReleaseYear <= 2100 {
		return a.ReleaseYear
	}
	if m := trailingYearRe.FindString(a.Title); m != "" {
		if ym := yearTokenRe.FindString(m); ym != "" {
			if y, err := strconv.Atoi(ym); err == nil {
				return y
			}
		}
	}
	if len(a.OriginalDate) >= 4 {
		if y, err := strconv.Atoi(a.OriginalDate[:4]); err == nil && y >= 1900 && y <= 2100 {
			return y
		}
	}
	return 0
}

// MatchTitle conservatively matches a HolyArrs movie or show against live
// Channels DVR jobs, rules, and guide airings.
func MatchTitle(now time.Time, title LibraryTitle, jobs []channels.Job, rules []channels.Rule, airings []channels.Airing, filter *SourceFilter) MatchResult {
	res := MatchResult{
		Title:        title,
		MatchedJobs:  []channels.Job{},
		MatchedRules: []channels.Rule{},
		Candidates:   []CandidateGroup{},
		Airings:      []MatchedAiring{},
	}
	wantNorm := NormalizeTitle(title.Name)
	if wantNorm == "" {
		return res
	}
	kind := strings.ToLower(strings.TrimSpace(title.Kind))
	if kind == "episode" {
		kind = "show"
	}

	nowSec := now.Unix()
	scheduledKey := make(map[string]bool)
	for _, j := range jobs {
		if j.Skipped || j.Failed || j.Dead {
			continue
		}
		if j.Time+j.Duration < nowSec {
			continue
		}
		rawJobTitle := j.Airing.Title
		if rawJobTitle == "" {
			rawJobTitle = j.Name
		}
		jy := AiringYear(j.Airing)
		if !titleMatches(wantNorm, rawJobTitle, kind, title.Year, jy) {
			continue
		}
		if kind == "movie" && title.Year > 0 && jy > 0 && abs(jy-title.Year) > 1 {
			continue
		}
		res.MatchedJobs = append(res.MatchedJobs, j)
		scheduledKey[jobKey(j.Airing)] = true
	}

	for _, r := range rules {
		if ruleMatchesTitle(r, wantNorm) {
			res.MatchedRules = append(res.MatchedRules, r)
		}
	}

	seenSeries := make(map[string]*CandidateGroup)
	for _, a := range airings {
		if a.Time+a.Duration < nowSec {
			continue
		}
		if filter.Excluded(a) {
			continue
		}
		cat := CategoryKind(a.Categories)
		if cat == "sports" {
			continue
		}
		if kind == "movie" && cat != "movie" {
			continue
		}
		if kind == "show" && cat == "movie" {
			continue
		}
		ay := AiringYear(a)
		if !titleMatches(wantNorm, a.Title, kind, title.Year, ay) {
			continue
		}

		conf := "high"
		reason := ""
		if kind == "movie" && title.Year > 0 {
			switch {
			case ay == title.Year:
				conf = "high"
			case ay == 0:
				conf = "ambiguous"
				reason = "missing release year in guide"
			case abs(ay-title.Year) == 1:
				conf = "ambiguous"
				reason = "year differs by 1"
			default:
				continue
			}
		}

		sid := a.SeriesID
		if sid == "" {
			sid = a.ProgramID
		}
		badge := SourceBadge(a)
		if sid != "" {
			if g, ok := seenSeries[sid]; ok {
				g.Count++
			} else {
				seenSeries[sid] = &CandidateGroup{
					SeriesID:    sid,
					Title:       a.Title,
					Year:        ay,
					SourceBadge: badge,
					Count:       1,
				}
			}
		}

		res.Airings = append(res.Airings, MatchedAiring{
			Ref:           channels.AiringRef(a),
			Source:        a.Source,
			SourceBadge:   badge,
			Channel:       a.Channel,
			Time:          a.Time,
			Duration:      a.Duration,
			Title:         a.Title,
			EpisodeTitle:  a.EpisodeTitle,
			SeriesID:      sid,
			ProgramID:     a.ProgramID,
			SeasonNumber:  a.SeasonNumber,
			EpisodeNumber: a.EpisodeNumber,
			ReleaseYear:   ay,
			Category:      cat,
			Confidence:    conf,
			Reason:        reason,
			Scheduled:     scheduledKey[jobKey(a)],
			QualityLabel:  EstimateQuality(a).Label,
		})
	}

	sort.Slice(res.Airings, func(i, j int) bool {
		if res.Airings[i].Time != res.Airings[j].Time {
			return res.Airings[i].Time < res.Airings[j].Time
		}
		return res.Airings[i].Channel < res.Airings[j].Channel
	})
	for _, g := range seenSeries {
		res.Candidates = append(res.Candidates, *g)
	}
	sort.Slice(res.Candidates, func(i, j int) bool {
		if res.Candidates[i].Count != res.Candidates[j].Count {
			return res.Candidates[i].Count > res.Candidates[j].Count
		}
		return res.Candidates[i].SeriesID < res.Candidates[j].SeriesID
	})

	if len(res.Candidates) > 1 {
		res.Ambiguous = true
	}
	for _, a := range res.Airings {
		if a.Confidence == "ambiguous" {
			res.Ambiguous = true
			break
		}
	}
	return res
}

func titleMatches(wantNorm, rawAiringTitle, kind string, wantYear, airingYear int) bool {
	gotNorm := NormalizeTitle(rawAiringTitle)
	if gotNorm == wantNorm {
		return true
	}
	if kind == "movie" && wantYear > 0 && airingYear == wantYear {
		if idx := strings.IndexByte(rawAiringTitle, ':'); idx > 0 {
			if NormalizeTitle(rawAiringTitle[:idx]) == wantNorm {
				return true
			}
		}
		if gotNorm != "" && strings.HasPrefix(wantNorm, gotNorm+" ") {
			return true
		}
	}
	return false
}

func ruleMatchesTitle(r channels.Rule, wantNorm string) bool {
	if NormalizeTitle(r.Name) == wantNorm {
		return true
	}
	if r.EQ != nil {
		if t, ok := r.EQ["Title"]; ok && NormalizeTitle(t) == wantNorm {
			return true
		}
	}
	if r.IN != nil {
		switch v := r.IN["Title"].(type) {
		case string:
			if NormalizeTitle(v) == wantNorm {
				return true
			}
		case []any:
			for _, item := range v {
				if s, ok := item.(string); ok && NormalizeTitle(s) == wantNorm {
					return true
				}
			}
		case []string:
			for _, s := range v {
				if NormalizeTitle(s) == wantNorm {
					return true
				}
			}
		}
	}
	return false
}

func jobKey(a channels.Airing) string {
	return a.Channel + "|" + strconv.FormatInt(a.Time, 10)
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}
