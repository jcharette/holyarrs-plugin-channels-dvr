package match

import (
	"slices"
	"strings"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

// SourceFilter decides whether a Channels DVR airing comes from an excluded
// lineup or source (such as M3U-Tunarr or VIRTUAL by default).
type SourceFilter struct {
	tokens []string
}

// NewSourceFilter compiles exclude tokens for case-insensitive matching.
func NewSourceFilter(exclude []string) *SourceFilter {
	tokens := make([]string, 0, len(exclude))
	for _, e := range exclude {
		if t := strings.ToLower(strings.TrimSpace(e)); t != "" && !slices.Contains(tokens, t) {
			tokens = append(tokens, t)
		}
	}
	return &SourceFilter{tokens: tokens}
}

// Excluded reports whether a matches any configured exclusion token.
func (f *SourceFilter) Excluded(a channels.Airing) bool {
	if f == nil || len(f.tokens) == 0 {
		return false
	}
	src := strings.ToLower(a.Source)
	xmltvHeader := strings.ToLower(extractXMLTVHeader(a.Raw))
	for _, tok := range f.tokens {
		if strings.Contains(src, tok) {
			return true
		}
		if xmltvHeader != "" && strings.Contains(xmltvHeader, tok) {
			return true
		}
		for _, g := range a.Genres {
			if strings.EqualFold(strings.TrimSpace(g), tok) {
				return true
			}
		}
	}
	return false
}

// ExcludedName reports whether a lineup or device name matches any exclude token.
func (f *SourceFilter) ExcludedName(name string) bool {
	if f == nil || len(f.tokens) == 0 {
		return false
	}
	low := strings.ToLower(strings.TrimSpace(name))
	if low == "" {
		return false
	}
	for _, tok := range f.tokens {
		if strings.Contains(low, tok) {
			return true
		}
	}
	return false
}

// IsFASTSource reports whether an airing comes from an ad-supported FAST channel
// (Pluto, Samsung, or generic FAST). FAST streams may fill missing library slots
// but are excluded from quality upgrades.
func IsFASTSource(a channels.Airing) bool {
	switch SourceBadge(a) {
	case "Pluto", "Samsung", "FAST":
		return true
	default:
		return false
	}
}

// SourceBadge returns a short display label for an airing's source.
func SourceBadge(a channels.Airing) string {
	src := strings.ToLower(a.Source)
	rawLower := strings.ToLower(string(a.Raw))

	switch {
	case strings.Contains(src, "tunarr") || strings.Contains(rawLower, "tunarr"):
		return "Tunarr"
	case strings.Contains(src, "virtual"):
		return "Virtual"
	case strings.Contains(src, "tve"):
		return "TVE"
	case strings.Contains(src, "adbtuner") || strings.Contains(rawLower, "adbtuner"):
		return "ADBTuner"
	case strings.Contains(src, "fastchannels") || strings.Contains(rawLower, "fastchannels"):
		switch {
		case hasGenreOrRaw(a, rawLower, "pluto"):
			return "Pluto"
		case hasGenreOrRaw(a, rawLower, "samsung"):
			return "Samsung"
		case hasGenreOrRaw(a, rawLower, "paramount"):
			return "Paramount+"
		case hasGenreOrRaw(a, rawLower, "fox one"):
			return "FOX"
		case hasGenreOrRaw(a, rawLower, "philo"):
			return "Philo"
		default:
			return "FAST"
		}
	case src == "tms" || src == "":
		if isOTAChannel(a.Channel) {
			return "OTA"
		}
		return "Live TV"
	default:
		return "Live TV"
	}
}

// AiringCategory classifies an airing using Categories first, then falls back
// to Genres, episode metadata, and Gracenote/TMS ProgramID prefixes when XMLTV
// sources omit Categories.
func AiringCategory(a channels.Airing) string {
	if cat := CategoryKind(a.Categories); cat != "other" {
		return cat
	}
	for _, g := range a.Genres {
		lg := strings.ToLower(strings.TrimSpace(g))
		switch {
		case strings.Contains(lg, "sport"):
			return "sports"
		case lg == "movie" || lg == "feature film" || lg == "film":
			return "movie"
		}
	}
	if a.SeasonNumber > 0 || a.EpisodeNumber > 0 || strings.TrimSpace(a.EpisodeTitle) != "" {
		return "show"
	}
	pid := strings.ToUpper(strings.TrimSpace(a.ProgramID))
	switch {
	case strings.HasPrefix(pid, "MV"):
		return "movie"
	case strings.HasPrefix(pid, "EP") || strings.HasPrefix(pid, "SH"):
		return "show"
	}
	return "other"
}

// CategoryKind classifies a Channels DVR Categories slice.
func CategoryKind(categories []string) string {
	hasMovie := false
	hasShow := false
	for _, c := range categories {
		lc := strings.ToLower(strings.TrimSpace(c))
		switch {
		case strings.Contains(lc, "sport"):
			return "sports"
		case lc == "movie" || lc == "feature film" || lc == "film":
			hasMovie = true
		case lc == "episode" || lc == "series" || lc == "tv show" || lc == "miniseries":
			hasShow = true
		}
	}
	if hasMovie {
		return "movie"
	}
	if hasShow {
		return "show"
	}
	return "other"
}

func extractXMLTVHeader(raw []byte) string {
	if len(raw) == 0 {
		return ""
	}
	s := string(raw)
	// Keep only the <tv ...> and <channel ...> portion so show descriptions
	// mentioning words like "virtual" never cause false exclusions.
	idx := strings.Index(s, "<programme")
	if idx > 0 {
		return s[:idx]
	}
	if len(s) > 400 {
		return s[:400]
	}
	return s
}

func hasGenreOrRaw(a channels.Airing, rawLower, needle string) bool {
	for _, g := range a.Genres {
		if strings.Contains(strings.ToLower(g), needle) {
			return true
		}
	}
	return strings.Contains(rawLower, needle)
}

func isOTAChannel(ch string) bool {
	return strings.Contains(ch, ".")
}
