package match

import (
	"fmt"
	"strings"
	"time"
	"unicode"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

// QualityEstimate summarizes the expected broadcast tier of an airing from EPG tags.
type QualityEstimate struct {
	Resolution     int    `json:"resolution"`
	Source         string `json:"source"`
	ReleaseTag     string `json:"release_tag"`
	Label          string `json:"label"`
	EstimatedBytes int64  `json:"estimated_bytes"`
}

// EstimateQuality infers a conservative broadcast quality tier and size from EPG hints.
func EstimateQuality(a channels.Airing) QualityEstimate {
	var tokens []string
	for _, t := range a.Tags {
		tokens = append(tokens, strings.ToLower(t))
	}
	if len(a.Raw) > 0 {
		rawLow := strings.ToLower(string(a.Raw))
		for _, hint := range []string{"2160p", "4k", "uhd", "1080p", "1080i", "720p", "hdtv"} {
			if strings.Contains(rawLow, `"`+hint+`"`) || strings.Contains(rawLow, " "+hint+" ") {
				tokens = append(tokens, hint)
			}
		}
	}
	has := func(needles ...string) bool {
		for _, tok := range tokens {
			for _, n := range needles {
				if strings.Contains(tok, n) {
					return true
				}
			}
		}
		return false
	}

	var est QualityEstimate
	var bytesPerHour int64
	switch {
	case has("4k", "uhd", "2160p"):
		est = QualityEstimate{Resolution: 2160, Source: "hdtv", ReleaseTag: "2160p.HDTV.x265", Label: "4K HDTV"}
		bytesPerHour = 4 << 30
	case has("1080p", "1080i"):
		est = QualityEstimate{Resolution: 1080, Source: "hdtv", ReleaseTag: "1080p.HDTV.x264", Label: "1080p HDTV"}
		bytesPerHour = 1800 << 20
	case has("720p"):
		est = QualityEstimate{Resolution: 720, Source: "hdtv", ReleaseTag: "720p.HDTV.x264", Label: "720p HDTV"}
		bytesPerHour = 1200 << 20
	case has("hdtv", "hd"):
		est = QualityEstimate{Resolution: 720, Source: "hdtv", ReleaseTag: "720p.HDTV.x264", Label: "HDTV"}
		bytesPerHour = 1200 << 20
	default:
		est = QualityEstimate{Resolution: 480, Source: "sdtv", ReleaseTag: "480p.SDTV.x264", Label: "SDTV"}
		bytesPerHour = 500 << 20
	}

	dur := a.Duration
	if dur <= 0 {
		dur = 3600
	}
	estBytes := (bytesPerHour * dur) / 3600
	minBytes := int64(150 << 20)
	if CategoryKind(a.Categories) == "movie" {
		minBytes = 400 << 20
	}
	if estBytes < minBytes {
		estBytes = minBytes
	}
	est.EstimatedBytes = estBytes
	return est
}

// ReleaseName builds a scene-style name for HolyArrs' Quality Rules parser.
func ReleaseName(a channels.Airing) string {
	est := EstimateQuality(a)
	titleDots := dotify(NormalizeTitle(a.Title))
	if titleDots == "" {
		titleDots = "ChannelsDVR"
	}
	if CategoryKind(a.Categories) == "movie" {
		if y := AiringYear(a); y > 0 {
			return fmt.Sprintf("%s.%d.%s-ChannelsDVR", titleDots, y, est.ReleaseTag)
		}
		return fmt.Sprintf("%s.%s-ChannelsDVR", titleDots, est.ReleaseTag)
	}
	if a.SeasonNumber > 0 && a.EpisodeNumber > 0 {
		return fmt.Sprintf("%s.S%02dE%02d.%s-ChannelsDVR", titleDots, a.SeasonNumber, a.EpisodeNumber, est.ReleaseTag)
	}
	dateStr := ""
	if len(a.OriginalDate) >= 10 {
		dateStr = strings.ReplaceAll(a.OriginalDate[:10], "-", ".")
	} else if a.Time > 0 {
		dateStr = time.Unix(a.Time, 0).UTC().Format("2006.01.02")
	}
	if dateStr != "" {
		return fmt.Sprintf("%s.%s.%s-ChannelsDVR", titleDots, dateStr, est.ReleaseTag)
	}
	return fmt.Sprintf("%s.%s-ChannelsDVR", titleDots, est.ReleaseTag)
}

// LikelyUpgrade reports whether est is plausibly better than an existing copy.
// Broadcast HDTV is never flagged as an upgrade over remux/bluray/webdl/webrip.
func LikelyUpgrade(currentRes int, currentSource string, est QualityEstimate) bool {
	if currentRes <= 0 {
		return true
	}
	src := strings.ToLower(strings.TrimSpace(currentSource))
	switch src {
	case "remux", "bluray", "blu-ray", "webdl", "web-dl", "webrip", "web-rip", "web":
		return false
	case "cam", "ts", "telesync", "telecine", "tc", "workprint", "wp", "sdtv", "dvd", "dvdrip":
		return est.Resolution >= 720
	}
	return est.Resolution > currentRes
}

func dotify(norm string) string {
	fields := strings.Fields(norm)
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		var b strings.Builder
		for _, r := range f {
			if r <= unicode.MaxASCII && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
				b.WriteRune(r)
			}
		}
		if s := b.String(); s != "" {
			// Title-case each word for cleaner release readability.
			rs := []rune(s)
			rs[0] = unicode.ToUpper(rs[0])
			out = append(out, string(rs))
		}
	}
	return strings.Join(out, ".")
}
