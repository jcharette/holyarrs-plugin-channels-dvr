package app

import (
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/match"
)

const dvrPageLink = "/add-ons/channels-dvr/dvr"

// BuildHomeWidget formats the current Channels DVR snapshot as a valid HolyArrs Card.
func BuildHomeWidget(now time.Time, snap channels.Snapshot, reqAiringCount int) holyarrs.Card {
	card := holyarrs.Card{
		Title: "Channels DVR",
		Rows:  []holyarrs.CardRow{},
	}
	if !snap.Connected {
		sub := cleanCardText(snap.Error, 180)
		if sub == "" {
			sub = "Check server URL and allowed host settings"
		}
		card.Rows = append(card.Rows, holyarrs.CardRow{
			Value: "OFFLINE",
			Text:  "Cannot reach Channels DVR",
			Sub:   sub,
			Link:  dvrPageLink,
		})
		return card
	}

	nowSec := now.Unix()
	upcoming := make([]channels.Job, 0, len(snap.Jobs))
	for _, j := range snap.Jobs {
		if j.Skipped || j.Failed || j.Dead {
			continue
		}
		if j.Time+j.Duration < nowSec {
			continue
		}
		upcoming = append(upcoming, j)
	}
	slices.SortFunc(upcoming, func(a, b channels.Job) int {
		if a.Time < b.Time {
			return -1
		}
		if a.Time > b.Time {
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})

	card.Rows = append(card.Rows, holyarrs.CardRow{
		Value: clipRunes(fmt.Sprintf("%d", len(upcoming)), 12),
		Text:  "Scheduled recordings",
		Sub:   cleanCardText(fmt.Sprintf("%d active passes", len(snap.Rules)), 200),
		Link:  dvrPageLink,
	})
	if reqAiringCount > 0 {
		label := "Requests airing soon"
		if reqAiringCount == 1 {
			label = "Request airing soon"
		}
		card.Rows = append(card.Rows, holyarrs.CardRow{
			Value: clipRunes(fmt.Sprintf("%d", reqAiringCount), 12),
			Text:  label,
			Sub:   "Open Channels DVR Requests tab",
			Link:  dvrPageLink,
		})
	}

	limit := min(3, len(upcoming))
	for _, j := range upcoming[:limit] {
		name := j.Airing.Title
		if name == "" {
			name = j.Name
		}
		if j.Airing.EventTitle != "" {
			name = j.Airing.EventTitle
		}
		t := time.Unix(j.Time, 0).In(now.Location())
		ch := j.Airing.Channel
		if ch == "" && len(j.Channels) > 0 {
			ch = j.Channels[0]
		}
		sub := t.Format("Mon 3:04 PM")
		if ch != "" {
			sub += " on Ch " + ch
		}
		card.Rows = append(card.Rows, holyarrs.CardRow{
			Value: clipRunes(t.Format("3:04 PM"), 12),
			Text:  cleanCardText(name, 200),
			Sub:   cleanCardText(sub, 200),
			Link:  dvrPageLink,
		})
	}
	return card
}

// BuildTitleCard returns a HolyArrs title-section card for matching DVR state,
// or nil when nothing is scheduled or airing.
func BuildTitleCard(now time.Time, res match.MatchResult) *holyarrs.Card {
	if len(res.MatchedJobs) == 0 && len(res.Airings) == 0 {
		return nil
	}
	kind := strings.ToLower(res.Title.Kind)
	if kind != "movie" && kind != "show" {
		kind = "show"
	}
	link := fmt.Sprintf("/add-ons/channels-dvr/record?title_id=%d&kind=%s", res.Title.ID, kind)

	rows := make([]holyarrs.CardRow, 0, 6)
	for _, j := range res.MatchedJobs {
		if len(rows) >= 2 {
			break
		}
		t := time.Unix(j.Time, 0).In(now.Location())
		text := j.Airing.Title
		if j.Airing.EpisodeTitle != "" {
			text = j.Airing.EpisodeTitle
		}
		if text == "" {
			text = j.Name
		}
		ch := j.Airing.Channel
		if ch == "" && len(j.Channels) > 0 {
			ch = j.Channels[0]
		}
		sub := "Scheduled " + t.Format("Mon Jan 2, 3:04 PM")
		if ch != "" {
			sub += " on Ch " + ch
		}
		rows = append(rows, holyarrs.CardRow{
			Value: "REC",
			Text:  cleanCardText(text, 200),
			Sub:   cleanCardText(sub, 200),
			Link:  link,
		})
	}

	airingShown := 0
	for _, a := range res.Airings {
		if a.Scheduled {
			continue
		}
		if airingShown >= 4 {
			break
		}
		t := time.Unix(a.Time, 0).In(now.Location())
		text := a.Title
		if a.EpisodeTitle != "" {
			text = a.EpisodeTitle
		}
		sub := fmt.Sprintf("%s on Ch %s (%s)", t.Format("Mon Jan 2, 3:04 PM"), a.Channel, a.SourceBadge)
		if a.Confidence == "ambiguous" && a.Reason != "" {
			sub += " - check match"
		}
		val := "AIRING"
		if a.Confidence == "ambiguous" {
			val = "MAYBE"
		}
		rows = append(rows, holyarrs.CardRow{
			Value: val,
			Text:  cleanCardText(text, 200),
			Sub:   cleanCardText(sub, 200),
			Link:  link,
		})
		airingShown++
	}
	if len(rows) == 0 {
		return nil
	}
	return &holyarrs.Card{
		Title: "Channels DVR",
		Rows:  rows,
	}
}

func cleanCardText(s string, maxRunes int) string {
	s = strings.ReplaceAll(s, "<", "")
	s = strings.ReplaceAll(s, ">", "")
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.ReplaceAll(s, "\t", " ")
	s = strings.TrimSpace(s)
	return clipRunes(s, maxRunes)
}

func clipRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	r := []rune(s)
	return string(r[:maxRunes])
}
