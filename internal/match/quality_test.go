package match

import (
	"testing"

	"holyarrs-plugin-channels-dvr/internal/channels"
)

func TestEstimateQualityAndReleaseName(t *testing.T) {
	movie := channels.Airing{
		Title:       "Star Wars: A New Hope (1977)",
		ReleaseYear: 1977,
		Duration:    7200,
		Categories:  []string{"Movie", "Feature Film"},
		Tags:        []string{"CC", "HD 1080i", "HDTV"},
	}
	est := EstimateQuality(movie)
	if est.Resolution != 1080 || est.Source != "hdtv" || est.Label != "1080p HDTV" {
		t.Fatalf("unexpected movie estimate: %+v", est)
	}
	rn := ReleaseName(movie)
	want := "Star.Wars.A.New.Hope.1977.1080p.HDTV.x264-ChannelsDVR"
	if rn != want {
		t.Fatalf("ReleaseName = %q, want %q", rn, want)
	}

	ep := channels.Airing{
		Title:         "Batman",
		SeasonNumber:  2,
		EpisodeNumber: 31,
		Duration:      1800,
		Categories:    []string{"Episode", "Series"},
		Tags:          []string{"CC"},
	}
	epName := ReleaseName(ep)
	if epName != "Batman.S02E31.480p.SDTV.x264-ChannelsDVR" {
		t.Fatalf("ep ReleaseName = %q", epName)
	}
}

func TestLikelyUpgradeNeverBeatsRemuxOrWebDL(t *testing.T) {
	hd1080 := QualityEstimate{Resolution: 1080, Source: "hdtv"}
	hd720 := QualityEstimate{Resolution: 720, Source: "hdtv"}
	sd := QualityEstimate{Resolution: 480, Source: "sdtv"}

	if !LikelyUpgrade(0, "", sd) {
		t.Fatal("missing copy should always be upgrade")
	}
	if LikelyUpgrade(2160, "remux", hd1080) {
		t.Fatal("HDTV must not beat 2160p remux")
	}
	if LikelyUpgrade(1080, "bluray", hd1080) {
		t.Fatal("HDTV must not beat bluray")
	}
	if LikelyUpgrade(720, "webdl", hd1080) {
		t.Fatal("HDTV must not beat WEB-DL")
	}
	if !LikelyUpgrade(480, "sdtv", hd720) {
		t.Fatal("720p HDTV should upgrade 480p SDTV")
	}
	if LikelyUpgrade(720, "hdtv", hd720) {
		t.Fatal("equal HDTV tier is not an upgrade")
	}
}
