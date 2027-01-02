package match

import (
	"slices"
	"strings"
	"sync"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

// SourceFilter decides whether a Channels DVR airing comes from an excluded
// lineup or source (such as M3U-Tunarr or VIRTUAL by default).
type SourceFilter struct {
	tokens      []string
	mu          sync.RWMutex
	chanDevices map[string][]string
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

// SetDevices updates the channel-number to device ID/name map used to resolve
// Gracenote/TMS airings whose Airing.Source field does not identify the tuner.
func (f *SourceFilter) SetDevices(devices []channels.Device) {
	if f == nil {
		return
	}
	next := make(map[string][]string)
	for _, dev := range devices {
		id := strings.TrimSpace(dev.DeviceID)
		name := strings.TrimSpace(dev.FriendlyName)
		if id == "" && name == "" {
			continue
		}
		for _, ch := range dev.Channels {
			num := strings.TrimSpace(ch.GuideNumber)
			if num == "" {
				continue
			}
			cur := next[num]
			if id != "" && !slices.Contains(cur, id) {
				cur = append(cur, id)
			}
			if name != "" && !slices.Contains(cur, name) {
				cur = append(cur, name)
			}
			next[num] = cur
		}
	}
	f.mu.Lock()
	f.chanDevices = next
	f.mu.Unlock()
}

// DeviceHint returns the mapped device ID and friendly name for a's channel.
func (f *SourceFilter) DeviceHint(a channels.Airing) string {
	if f == nil {
		return ""
	}
	f.mu.RLock()
	defer f.mu.RUnlock()
	if len(f.chanDevices) == 0 {
		return ""
	}
	var names []string
	add := func(ch string) {
		ch = strings.TrimSpace(ch)
		if ch == "" {
			return
		}
		for _, n := range f.chanDevices[ch] {
			if !slices.Contains(names, n) {
				names = append(names, n)
			}
		}
	}
	add(a.Channel)
	if len(names) == 0 {
		for _, ch := range a.Channels {
			add(ch)
		}
	}
	return strings.Join(names, " ")
}

// Excluded reports whether a matches any configured exclusion token.
func (f *SourceFilter) Excluded(a channels.Airing) bool {
	if f == nil || len(f.tokens) == 0 {
		return false
	}
	src := strings.ToLower(a.Source)
	xmltvHeader := strings.ToLower(extractXMLTVHeader(a.Raw))
	deviceHint := strings.ToLower(f.DeviceHint(a))
	for _, tok := range f.tokens {
		if strings.Contains(src, tok) {
			return true
		}
		if xmltvHeader != "" && strings.Contains(xmltvHeader, tok) {
			return true
		}
		if deviceHint != "" && strings.Contains(deviceHint, tok) {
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

// IsFASTBadge reports whether a source badge belongs to an ad-supported FAST channel.
func IsFASTBadge(badge string) bool {
	switch badge {
	case "Pluto", "Samsung", "FAST":
		return true
	default:
		return false
	}
}

// IsFASTSource reports whether an airing comes from an ad-supported FAST channel
// (Pluto, Samsung, or generic FAST). FAST streams may fill missing library slots
// but are excluded from quality upgrades.
func IsFASTSource(a channels.Airing) bool {
	return IsFASTBadge(SourceBadge(a))
}

// IsFASTSource reports whether an airing comes from an ad-supported FAST channel,
// taking into account mapped device names.
func (f *SourceFilter) IsFASTSource(a channels.Airing) bool {
	return IsFASTBadge(f.SourceBadge(a))
}

// SourceBadge returns a short display label for an airing's source.
func SourceBadge(a channels.Airing) string {
	return SourceBadgeWithHint(a, "")
}

// SourceBadge returns a short display label for an airing's source, taking into
// account mapped device names.
func (f *SourceFilter) SourceBadge(a channels.Airing) string {
	return SourceBadgeWithHint(a, f.DeviceHint(a))
}

// SourceBadgeWithHint returns a short display label for an airing's source,
// using deviceHint (e.g. DeviceID + FriendlyName) when Airing.Source is generic.
func SourceBadgeWithHint(a channels.Airing, deviceHint string) string {
	src := strings.ToLower(a.Source)
	rawLower := strings.ToLower(string(a.Raw))
	hintLower := strings.ToLower(deviceHint)
	hasHint := func(sub string) bool {
		return strings.Contains(src, sub) || strings.Contains(rawLower, sub) || strings.Contains(hintLower, sub)
	}

	switch {
	case hasHint("tunarr"):
		return "Tunarr"
	case strings.Contains(src, "virtual") || strings.Contains(hintLower, "virtual"):
		return "Virtual"
	case hasHint("tve"):
		return "TVE"
	case hasHint("adbtuner"):
		return "ADBTuner"
	case hasHint("fastchannels") || strings.Contains(hintLower, "pluto") || strings.Contains(hintLower, "samsung"):
		switch {
		case hasGenreOrRaw(a, rawLower, "pluto") || strings.Contains(hintLower, "pluto"):
			return "Pluto"
		case hasGenreOrRaw(a, rawLower, "samsung") || strings.Contains(hintLower, "samsung"):
			return "Samsung"
		case hasGenreOrRaw(a, rawLower, "paramount") || strings.Contains(hintLower, "paramount"):
			return "Paramount+"
		case hasGenreOrRaw(a, rawLower, "fox one") || strings.Contains(hintLower, "fox one"):
			return "FOX"
		case hasGenreOrRaw(a, rawLower, "philo") || strings.Contains(hintLower, "philo"):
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
