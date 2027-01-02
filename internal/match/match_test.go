package match

import (
	"encoding/json"
	"testing"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

func TestSourceFilterExcludesTunarrAndVirtualOnly(t *testing.T) {
	f := NewSourceFilter([]string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"})

	tunarr := channels.Airing{
		Source: "xmltv:Tunarr",
		Raw:    json.RawMessage(`{"xmltv":"<tv generator-info-name=\"Tunarr\"><programme>"}`),
	}
	if !f.Excluded(tunarr) {
		t.Fatal("expected Tunarr airing to be excluded")
	}
	virt := channels.Airing{Source: "VIRTUAL"}
	if !f.Excluded(virt) {
		t.Fatal("expected VIRTUAL airing to be excluded")
	}
	otaWithVirtualPlot := channels.Airing{
		Source: "tms",
		Raw:    json.RawMessage(`{"xmltv":"<tv generator-info-name=\"TMS\"><programme>A story about virtual reality"}`),
	}
	if f.Excluded(otaWithVirtualPlot) {
		t.Fatal("plot text mentioning 'virtual' must not exclude legitimate airing")
	}
}

func TestMatchMovieExactAmbiguousAndSportsRejected(t *testing.T) {
	now := time.Unix(1700000000, 0)
	filter := NewSourceFilter([]string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"})
	title := LibraryTitle{ID: 1, Kind: "movie", Name: "Arrival", Year: 2016}

	airings := []channels.Airing{
		{
			Source:      "tms",
			Channel:     "6086",
			Time:        now.Unix() + 3600,
			Duration:    7200,
			Title:       "Arrival (2016)",
			Categories:  []string{"Movie", "Feature Film"},
			SeriesID:    "MV1",
			ProgramID:   "MV1",
			ReleaseYear: 2016,
		},
		{
			Source:      "tms",
			Channel:     "6087",
			Time:        now.Unix() + 7200,
			Duration:    7200,
			Title:       "Arrival (1996)",
			Categories:  []string{"Movie"},
			SeriesID:    "MV2",
			ProgramID:   "MV2",
			ReleaseYear: 1996,
		},
		{
			Source:      "tms",
			Channel:     "6088",
			Time:        now.Unix() + 5000,
			Duration:    7200,
			Title:       "Arrival",
			Categories:  []string{"Sports", "Sports event"},
			ProgramID:   "SP1",
			ReleaseYear: 2016,
		},
		{
			Source:      "xmltv:FastChannels",
			Channel:     "2001",
			Time:        now.Unix() + 9000,
			Duration:    7200,
			Title:       "Arrival (2016)",
			Categories:  []string{"Movie"},
			SeriesID:    "pluto-arr",
			ProgramID:   "pluto-arr",
			ReleaseYear: 2016,
			Raw:         json.RawMessage(`{"xmltv":"<tv generator-info-name=\"Tunarr\">"}`),
		},
	}
	jobs := []channels.Job{{
		ID:       "j1",
		Name:     "Arrival (2016)",
		Time:     now.Unix() + 3600,
		Duration: 7200,
		Airing:   airings[0],
	}}

	res := MatchTitle(now, title, jobs, nil, airings, filter)
	if len(res.Airings) != 1 {
		t.Fatalf("got %d airings, want 1: %+v", len(res.Airings), res.Airings)
	}
	if !res.Airings[0].Scheduled || res.Airings[0].Confidence != "high" {
		t.Fatalf("unexpected match: %+v", res.Airings[0])
	}
	if len(res.MatchedJobs) != 1 {
		t.Fatalf("expected 1 matched job, got %d", len(res.MatchedJobs))
	}
}

func TestMatchShowDetectsMultiSeriesAmbiguity(t *testing.T) {
	now := time.Unix(1700000000, 0)
	title := LibraryTitle{ID: 2, Kind: "show", Name: "Batman"}
	airings := []channels.Airing{
		{
			Source:     "tms",
			Channel:    "38.2",
			Time:       now.Unix() + 1800,
			Duration:   1800,
			Title:      "Batman",
			Categories: []string{"Episode", "Series"},
			SeriesID:   "184053",
			ProgramID:  "EP1",
		},
		{
			Source:     "xmltv:FastChannels",
			Channel:    "20010",
			Time:       now.Unix() + 3600,
			Duration:   1800,
			Title:      "Batman",
			Categories: []string{"Episode", "Series"},
			SeriesID:   "pluto-batman-92",
			ProgramID:  "EP2",
		},
	}
	res := MatchTitle(now, title, nil, nil, airings, NewSourceFilter(nil))
	if !res.Ambiguous || len(res.Candidates) != 2 {
		t.Fatalf("expected ambiguous with 2 candidates, got ambiguous=%v candidates=%+v", res.Ambiguous, res.Candidates)
	}
}

func TestMatchMovieColonSubtitleSameYearOnly(t *testing.T) {
	now := time.Unix(1700000000, 0)
	title := LibraryTitle{ID: 50, Kind: "movie", Name: "Star Wars", Year: 1977}
	airings := []channels.Airing{
		{
			Source:       "tms",
			Channel:      "6086",
			Time:         now.Unix() + 3600,
			Duration:     10800,
			Title:        "Star Wars: A New Hope (1977)",
			OriginalDate: "1977-05-25",
			Categories:   []string{"Movie", "Feature Film"},
			SeriesID:     "MV009362150000",
			ProgramID:    "MV009362150000",
		},
		{
			Source:       "tms",
			Channel:      "6086",
			Time:         now.Unix() + 7200,
			Duration:     10800,
			Title:        "Star Wars: The Empire Strikes Back (1980)",
			OriginalDate: "1980-05-21",
			Categories:   []string{"Movie", "Feature Film"},
			SeriesID:     "MV007846800000",
			ProgramID:    "MV007846800000",
		},
		{
			Source:       "tms",
			Channel:      "6086",
			Time:         now.Unix() + 10800,
			Duration:     10800,
			Title:        "Star Wars: Return of the Jedi (1983)",
			OriginalDate: "1983-05-25",
			Categories:   []string{"Movie", "Feature Film"},
			SeriesID:     "MV007846750000",
			ProgramID:    "MV007846750000",
		},
	}
	res := MatchTitle(now, title, nil, nil, airings, NewSourceFilter(nil))
	if len(res.Airings) != 1 {
		t.Fatalf("got %d airings, want 1: %+v", len(res.Airings), res.Airings)
	}
	if res.Airings[0].SeriesID != "MV009362150000" || res.Airings[0].Confidence != "high" {
		t.Fatalf("unexpected match: %+v", res.Airings[0])
	}
}

func TestAiringCategoryAndPhiloBadgeFallbacks(t *testing.T) {
	cases := []struct {
		name      string
		airing    channels.Airing
		wantCat   string
		wantBadge string
	}{
		{
			name: "fastchannels tv episode without categories",
			airing: channels.Airing{
				Source:        "xmltv:FastChannels",
				Genres:        []string{"Comedy", "Philo"},
				SeasonNumber:  23,
				EpisodeNumber: 8,
				EpisodeTitle:  "Turd Burglars",
			},
			wantCat:   "show",
			wantBadge: "Philo",
		},
		{
			name: "sports genre without categories",
			airing: channels.Airing{
				Source: "xmltv:Test",
				Genres: []string{"Sports"},
			},
			wantCat:   "sports",
			wantBadge: "Live TV",
		},
		{
			name: "movie program id prefix",
			airing: channels.Airing{
				Source:    "tms",
				Channel:   "6086",
				ProgramID: "MV001234",
			},
			wantCat:   "movie",
			wantBadge: "Live TV",
		},
		{
			name: "episode program id prefix",
			airing: channels.Airing{
				Source:    "tms",
				Channel:   "5.1",
				ProgramID: "EP001234",
			},
			wantCat:   "show",
			wantBadge: "OTA",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := AiringCategory(tc.airing); got != tc.wantCat {
				t.Fatalf("AiringCategory() = %q, want %q", got, tc.wantCat)
			}
			if got := SourceBadge(tc.airing); got != tc.wantBadge {
				t.Fatalf("SourceBadge() = %q, want %q", got, tc.wantBadge)
			}
		})
	}
}

func TestIsFASTSourceAndExcludedName(t *testing.T) {
	f := NewSourceFilter([]string{"M3U-Tunarr", "VIRTUAL", "tunarr", "virtual"})
	if !f.ExcludedName("M3U-Tunarr") || !f.ExcludedName("Virtual Channels") || f.ExcludedName("TVE-Philo") {
		t.Fatal("unexpected ExcludedName results")
	}
	if !IsFASTSource(channels.Airing{Source: "xmltv:FastChannels", Genres: []string{"Pluto TV"}}) {
		t.Fatal("expected Pluto to be FAST")
	}
	if !IsFASTSource(channels.Airing{Source: "xmltv:FastChannels", Genres: []string{"Samsung TV Plus"}}) {
		t.Fatal("expected Samsung to be FAST")
	}
	if !IsFASTSource(channels.Airing{Source: "xmltv:FastChannels"}) {
		t.Fatal("expected generic FastChannels to be FAST")
	}
	if IsFASTSource(channels.Airing{Source: "xmltv:FastChannels", Genres: []string{"Philo"}}) {
		t.Fatal("Philo should not be classified as FAST")
	}
	if IsFASTSource(channels.Airing{Source: "tms", Channel: "5.1"}) {
		t.Fatal("OTA should not be classified as FAST")
	}
}

func TestSourceFilterDeviceMapping(t *testing.T) {
	devices := []channels.Device{
		{DeviceID: "10C06D6C", FriendlyName: "HDFX-4K", Channels: []channels.DeviceChannel{{GuideNumber: "5.1"}}},
		{DeviceID: "M3U-FastChannels Pluto TV US", FriendlyName: "FastChannels Pluto TV US", Channels: []channels.DeviceChannel{{GuideNumber: "200202"}}},
		{DeviceID: "TVE-Philo", FriendlyName: "Philo", Channels: []channels.DeviceChannel{{GuideNumber: "6112"}}},
		{DeviceID: "M3U-ADBTuner", FriendlyName: "ADBTuner", Channels: []channels.DeviceChannel{{GuideNumber: "5015"}}},
	}

	f := NewSourceFilter([]string{"M3U-FastChannels", "TVE-Philo"})
	f.SetDevices(devices)

	pluto := channels.Airing{Source: "tms", Channel: "200202"}
	if got := f.SourceBadge(pluto); got != "Pluto" {
		t.Fatalf("pluto SourceBadge = %q, want Pluto", got)
	}
	if !f.IsFASTSource(pluto) {
		t.Fatal("expected TMS airing mapped to Pluto TV to be FAST")
	}
	if !f.Excluded(pluto) {
		t.Fatal("expected TMS airing mapped to M3U-FastChannels to be excluded")
	}

	fPluto := NewSourceFilter([]string{"pluto"})
	fPluto.SetDevices(devices)
	if !fPluto.Excluded(pluto) {
		t.Fatal("expected pluto token to exclude TMS airing mapped to Pluto TV")
	}

	tve := channels.Airing{Source: "tms", Channel: "6112"}
	if got := f.SourceBadge(tve); got != "TVE" {
		t.Fatalf("tve SourceBadge = %q, want TVE", got)
	}
	if f.IsFASTSource(tve) {
		t.Fatal("TVE should not be classified as FAST")
	}
	if !f.Excluded(tve) {
		t.Fatal("expected TMS airing mapped to TVE-Philo to be excluded")
	}

	ota := channels.Airing{Source: "tms", Channel: "5.1"}
	if got := f.SourceBadge(ota); got != "OTA" {
		t.Fatalf("ota SourceBadge = %q, want OTA", got)
	}
	if f.IsFASTSource(ota) || f.Excluded(ota) {
		t.Fatal("OTA should not be FAST or excluded")
	}

	adb := channels.Airing{Source: "tms", Channel: "5015"}
	if got := f.SourceBadge(adb); got != "ADBTuner" {
		t.Fatalf("adb SourceBadge = %q, want ADBTuner", got)
	}
	if f.IsFASTSource(adb) || f.Excluded(adb) {
		t.Fatal("ADBTuner should not be FAST or excluded")
	}
}

func TestSourceFilterHiddenAndDisabledChannels(t *testing.T) {
	var rawDevs []channels.Device
	data := []byte(`[
		{"DeviceID":"TVE-Philo","FriendlyName":"Philo","Channels":[
			{"GuideNumber":"6112","Hidden":1},
			{"GuideNumber":"6113","Hidden":true},
			{"GuideNumber":"6114","Disabled":1},
			{"GuideNumber":"5741","Hidden":1}
		]},
		{"DeviceID":"M3U-ADBTuner","FriendlyName":"ADBTuner","Channels":[
			{"GuideNumber":"5741"}
		]},
		{"DeviceID":"M3U-Off","FriendlyName":"Off","Disabled":true,"Channels":[
			{"GuideNumber":"9999"}
		]}
	]`)
	if err := json.Unmarshal(data, &rawDevs); err != nil {
		t.Fatalf("unmarshal devices: %v", err)
	}

	// Hidden/disabled channels are always excluded even with empty exclude_sources.
	f := NewSourceFilter(nil)
	f.SetDevices(rawDevs)

	for _, ch := range []string{"6112", "6113", "6114", "9999"} {
		if !f.Excluded(channels.Airing{Source: "tms", Channel: ch}) {
			t.Fatalf("expected channel %s to be excluded", ch)
		}
	}
	// Channel number collision: 5741 is visible on ADBTuner, so it must remain allowed.
	if f.Excluded(channels.Airing{Source: "tms", Channel: "5741"}) {
		t.Fatal("expected colliding visible channel 5741 not to be excluded")
	}
}

func TestSourceFilterChannelFailCooldown(t *testing.T) {
	now := time.Date(2027, 1, 2, 16, 0, 0, 0, time.UTC)
	f := NewSourceFilter(nil)

	jobs := []channels.Job{
		{ID: "j-recent", UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(), Failed: true, Error: "403", Channels: []string{"6112"}},
		{ID: "j-old", UpdatedAt: now.Add(-7 * time.Hour).UnixMilli(), Failed: true, Error: "403", Channels: []string{"6113"}},
		{ID: "j-healed", UpdatedAt: now.Add(-2 * time.Hour).UnixMilli(), Dead: true, Error: "403", Channels: []string{"5741"}},
	}
	files := []channels.DVRFile{
		{ID: "f-ok", Completed: true, Airing: channels.Airing{Channel: "5741", Time: now.Add(-1 * time.Hour).Unix(), Duration: 1800}},
	}
	f.NoteJobs(jobs, files, now)

	if !f.ChannelInCooldown("6112", now) {
		t.Fatal("expected 6112 to be in cooldown (<6h)")
	}
	if f.ChannelInCooldown("6113", now) {
		t.Fatal("expected 6113 cooldown to be expired (>=6h)")
	}
	if f.ChannelInCooldown("5741", now) {
		t.Fatal("expected 5741 to self-heal after clean completed recording")
	}
}
