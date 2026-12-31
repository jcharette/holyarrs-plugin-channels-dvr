package dvrsource

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"holyarrs-plugin-channels-dvr/internal/channels"
	"holyarrs-plugin-channels-dvr/internal/holyarrs"
	"holyarrs-plugin-channels-dvr/internal/match"
)

// GrabDescriptor is the JSON payload returned by plugin://channels-dvr/grab?ref=<ref>.
type GrabDescriptor struct {
	Ref    string          `json:"ref"`
	Airing channels.Airing `json:"airing"`
}

// FeedCall mirrors HolyArrs hooks.FeedCall.
type FeedCall struct {
	Method string `json:"method"`
	Path   string `json:"path"`
	Query  string `json:"query,omitempty"`
}

type capsXML struct {
	XMLName xml.Name `xml:"caps"`
	Server  struct {
		Title string `xml:"title,attr"`
	} `xml:"server"`
	Limits struct {
		Max int `xml:"max,attr"`
	} `xml:"limits"`
	Searching struct {
		Search capsSearchXML `xml:"search"`
		Movie  capsSearchXML `xml:"movie-search"`
		TV     capsSearchXML `xml:"tv-search"`
	} `xml:"searching"`
	Categories struct {
		Category []capsCatXML `xml:"category"`
	} `xml:"categories"`
}

type capsSearchXML struct {
	Available       string `xml:"available,attr"`
	SupportedParams string `xml:"supportedParams,attr"`
}

type capsCatXML struct {
	ID   int    `xml:"id,attr"`
	Name string `xml:"name,attr"`
}

type rssXML struct {
	XMLName xml.Name      `xml:"rss"`
	Version string        `xml:"version,attr"`
	Torznab string        `xml:"xmlns:torznab,attr"`
	Channel rssChannelXML `xml:"channel"`
}

type rssChannelXML struct {
	Title string       `xml:"title"`
	Items []rssItemXML `xml:"item"`
}

type rssItemXML struct {
	Title     string       `xml:"title"`
	GUID      string       `xml:"guid"`
	Link      string       `xml:"link"`
	PubDate   string       `xml:"pubDate"`
	Size      int64        `xml:"size"`
	Enclosure rssEnclXML   `xml:"enclosure"`
	Attrs     []rssAttrXML `xml:"torznab:attr"`
}

type rssEnclXML struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type rssAttrXML struct {
	Name  string `xml:"name,attr"`
	Value string `xml:"value,attr"`
}

// HandleReleaseFetch serves HolyArrs' sources.releases hook (Torznab-style XML + /grab descriptor).
func (h *Handler) HandleReleaseFetch(ctx context.Context, call FeedCall) holyarrs.FeedAnswer {
	switch call.Path {
	case "/grab":
		return h.handleGrab(call.Query)
	case "/api", "/", "":
		return h.handleAPI(ctx, call.Query)
	default:
		return holyarrs.FeedAnswer{Status: 404, Type: "text/plain", Body: []byte("not found")}
	}
}

func (h *Handler) handleGrab(rawQuery string) holyarrs.FeedAnswer {
	vals, _ := url.ParseQuery(rawQuery)
	ref := strings.TrimSpace(vals.Get("ref"))
	if ref == "" {
		return holyarrs.FeedAnswer{Status: 400, Type: "text/plain", Body: []byte("missing ref")}
	}
	ar, ok := h.cache.LookupAiring(ref)
	if !ok {
		return holyarrs.FeedAnswer{Status: 404, Type: "text/plain", Body: []byte("airing expired")}
	}
	b, err := json.Marshal(GrabDescriptor{Ref: ref, Airing: ar})
	if err != nil {
		return holyarrs.FeedAnswer{Status: 500, Type: "text/plain", Body: []byte("encode error")}
	}
	return holyarrs.FeedAnswer{Status: 200, Type: "application/json", Body: b}
}

func (h *Handler) handleAPI(ctx context.Context, rawQuery string) holyarrs.FeedAnswer {
	vals, _ := url.ParseQuery(rawQuery)
	t := strings.ToLower(strings.TrimSpace(vals.Get("t")))
	if t == "caps" {
		var c capsXML
		c.Server.Title = "Channels DVR"
		c.Limits.Max = 100
		c.Searching.Search = capsSearchXML{Available: "yes", SupportedParams: "q"}
		c.Searching.Movie = capsSearchXML{Available: "yes", SupportedParams: "q"}
		c.Searching.TV = capsSearchXML{Available: "yes", SupportedParams: "q,season,ep"}
		c.Categories.Category = []capsCatXML{
			{ID: 2000, Name: "Movies"},
			{ID: 5000, Name: "TV"},
		}
		b, _ := xml.MarshalIndent(c, "", "  ")
		return holyarrs.FeedAnswer{
			Status: 200,
			Type:   "application/xml; charset=utf-8",
			Body:   append([]byte(xml.Header), b...),
		}
	}

	q := strings.TrimSpace(vals.Get("q"))
	season, _ := strconv.Atoi(strings.TrimSpace(vals.Get("season")))
	ep, _ := strconv.Atoi(strings.TrimSpace(vals.Get("ep")))

	var airings []channels.Airing
	var err error
	if q != "" {
		switch t {
		case "movie":
			airings, err = h.cache.SearchTitleAirings(ctx, q, "movie", 0)
		case "tvsearch":
			airings, err = h.cache.SearchTitleAirings(ctx, q, "show", 0)
		default:
			airings, err = h.cache.SearchAirings(ctx, q)
		}
		if err != nil {
			return holyarrs.FeedAnswer{Status: 502, Type: "text/plain", Body: []byte(err.Error())}
		}
	}

	now := h.now()
	nowSec := now.Unix()
	maxEnd := now.Add(time.Duration(h.cfg.DVRWindowHours) * time.Hour).Unix()
	items := make([]rssItemXML, 0, min(25, len(airings)))
	for _, ar := range airings {
		if ar.Time+ar.Duration < nowSec || ar.Time > maxEnd {
			continue
		}
		if h.filter.Excluded(ar) {
			continue
		}
		cat := match.CategoryKind(ar.Categories)
		if cat != "movie" && cat != "show" {
			continue
		}
		if t == "movie" && cat != "movie" {
			continue
		}
		if t == "tvsearch" && cat != "show" {
			continue
		}
		if season > 0 && ar.SeasonNumber > 0 && ar.SeasonNumber != season {
			continue
		}
		if ep > 0 && ar.EpisodeNumber > 0 && ar.EpisodeNumber != ep {
			continue
		}

		ref := h.cache.RememberAiring(ar)
		est := match.EstimateQuality(ar)
		link := fmt.Sprintf("plugin://channels-dvr/grab?ref=%s", url.QueryEscape(ref))
		catID := "2000"
		if cat == "show" {
			catID = "5000"
		}
		items = append(items, rssItemXML{
			Title:   match.ReleaseName(ar),
			GUID:    "channels-dvr:" + ref,
			Link:    link,
			PubDate: time.Unix(ar.Time, 0).UTC().Format(time.RFC1123Z),
			Size:    est.EstimatedBytes,
			Enclosure: rssEnclXML{
				URL:    link,
				Length: est.EstimatedBytes,
				Type:   "application/json",
			},
			Attrs: []rssAttrXML{
				{Name: "category", Value: catID},
				{Name: "size", Value: strconv.FormatInt(est.EstimatedBytes, 10)},
			},
		})
		if len(items) >= 50 {
			break
		}
	}

	feed := rssXML{
		Version: "2.0",
		Torznab: "http://torznab.com/schemas/2015/feed",
		Channel: rssChannelXML{
			Title: "Channels DVR",
			Items: items,
		},
	}
	b, _ := xml.MarshalIndent(feed, "", "  ")
	return holyarrs.FeedAnswer{
		Status: 200,
		Type:   "application/rss+xml; charset=utf-8",
		Body:   append([]byte(xml.Header), b...),
	}
}
