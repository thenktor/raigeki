package web

import (
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/thenktor/raigeki/engine/handlers"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/models"
)

// timeframe builds a db.Timeframe from the period query parameter, reusing the
// same timezone resolution as the JSON API (tz query param / cookie / force).
func timeframe(r *http.Request, period string) db.Timeframe {
	loc := handlers.TimeframeFromRequest(r).Timezone
	return db.Timeframe{Period: db.Period(period), Timezone: loc}
}

func tz(r *http.Request) *time.Location {
	return handlers.TimeframeFromRequest(r).Timezone
}

// imageURL returns a usable image URL or "" when the item has no image.
func imageURL(i models.ImageList) string {
	if i.Small == "" || !hasImageList(i) {
		return ""
	}
	return i.Medium
}

func hasImageList(i models.ImageList) bool {
	return i.Small != "" && !strings.Contains(i.Small, "00000000-0000-0000-0000-000000000000")
}

// ---------------------------------------------------------------------------
// view models
// ---------------------------------------------------------------------------

// itemRow is a single entry in a top-list (artists, albums, tracks).
type itemRow struct {
	Rank     int64
	Title    string
	Subtitle string
	// Artists is set for track rows, where the name of each artist links to
	// its page. Subtitle stays for rows without artist links.
	Artists      []artistLink
	Image        string
	URL          string
	Count        int64
	TimeListened int64
	BarWidth     int
	// Placeholder is the CSS class used when the item has no image.
	// Albums and tracks fall back to the disc artwork, artists to the silhouette.
	Placeholder string
}

type itemList struct {
	ID         string
	Title      string
	SeeMoreURL string
	Items      []itemRow
	Empty      string
}

func newItemList(id, title, seeMore string) *itemList {
	return &itemList{ID: id, Title: title, SeeMoreURL: seeMore, Empty: "Nothing here yet"}
}

func maxRankCount(items []itemRow) int64 {
	var m int64
	for _, i := range items {
		if i.Count > m {
			m = i.Count
		}
	}
	return m
}

func (l *itemList) finish() *itemList {
	m := maxRankCount(l.Items)
	for i := range l.Items {
		l.Items[i].BarWidth = barWidth(l.Items[i].Count, m)
	}
	return l
}

func artistRows(items []db.RankedItem[*models.Artist]) []itemRow {
	out := make([]itemRow, 0, len(items))
	for _, v := range items {
		a := v.Item
		out = append(out, itemRow{
			Rank:         rank(v.Rank),
			Title:        a.Name,
			Image:        imageURL(a.Image),
			URL:          "/artist/" + itoa(a.ID),
			Count:        a.ListenCount,
			TimeListened: a.TimeListened,
			Placeholder:  "artist",
		})
	}
	return out
}

func albumRows(items []db.RankedItem[*models.Album]) []itemRow {
	out := make([]itemRow, 0, len(items))
	for _, v := range items {
		a := v.Item
		out = append(out, itemRow{
			Rank:         rank(v.Rank),
			Title:        a.Title,
			Artists:      artistLinks(a.Artists),
			Image:        imageURL(a.Image),
			URL:          "/album/" + itoa(a.ID),
			Count:        a.ListenCount,
			TimeListened: a.TimeListened,
			Placeholder:  "disc",
		})
	}
	return out
}

func trackRows(items []db.RankedItem[*models.Track]) []itemRow {
	out := make([]itemRow, 0, len(items))
	for _, v := range items {
		a := v.Item
		out = append(out, itemRow{
			Rank:         rank(v.Rank),
			Title:        a.Title,
			Artists:      artistLinks(a.Artists),
			Image:        imageURL(a.Image),
			URL:          "/track/" + itoa(a.ID),
			Count:        a.ListenCount,
			TimeListened: a.TimeListened,
			Placeholder:  "disc",
		})
	}
	return out
}

func rank(r int64) int64 {
	if r <= 0 {
		return 0
	}
	return r
}

// listenRow is a single row of the listen feed.
type listenRow struct {
	TrackID     int32
	Track       string
	Artists     []artistLink
	Image       string
	Placeholder string
	When        time.Time
	Loc         *time.Location
}

func listenRows(items []*models.Listen, loc *time.Location) []listenRow {
	out := make([]listenRow, 0, len(items))
	for _, l := range items {
		out = append(out, listenRow{
			TrackID:     l.Track.ID,
			Track:       l.Track.Title,
			Artists:     artistLinks(l.Track.Artists),
			Image:       imageURL(l.Track.Image),
			Placeholder: "disc",
			When:        l.Time,
			Loc:         loc,
		})
	}
	return out
}

// nowPlayingView is the card at the top of the home page. It is nil when
// nothing is playing, and the card then renders to nothing at all.
type nowPlayingView struct {
	TrackID int32
	Title   string
	Artists []artistLink
	Image   string
}

func newNowPlayingView(t *models.Track) *nowPlayingView {
	if t == nil {
		return nil
	}
	return &nowPlayingView{
		TrackID: t.ID,
		Title:   t.Title,
		Artists: artistLinks(t.Artists),
		Image:   imageURL(t.Image),
	}
}

type pager struct {
	Page       int
	TotalPages int
	Total      int64
	FirstURL   string
	PrevURL    string
	NextURL    string
	LastURL    string

	// Path and Params describe the current view without the page parameter, so
	// a plain GET form can jump to a page without any JavaScript.
	Path   string
	Params []pagerParam
}

type pagerParam struct {
	Key   string
	Value string
}

func newPager(r *http.Request, page, limit int, total int64) *pager {
	totalPages := int((total + int64(limit) - 1) / int64(limit))
	if totalPages < 1 {
		totalPages = 1
	}
	p := &pager{
		Page:       page,
		TotalPages: totalPages,
		Total:      total,
		Path:       r.URL.Path,
	}

	for key, values := range r.URL.Query() {
		if key == "page" || len(values) == 0 || values[0] == "" {
			continue
		}
		p.Params = append(p.Params, pagerParam{Key: key, Value: values[0]})
	}
	sort.Slice(p.Params, func(i, j int) bool { return p.Params[i].Key < p.Params[j].Key })

	if page > 1 {
		p.FirstURL = urlWith(r, "page", "")
		p.PrevURL = urlWith(r, "page", itoa(int32(page-1)))
	}
	if page < totalPages {
		p.NextURL = urlWith(r, "page", itoa(int32(page+1)))
		p.LastURL = urlWith(r, "page", itoa(int32(totalPages)))
	}
	return p
}

type periodLink struct {
	Name   string
	Value  string
	URL    string
	Active bool
}

func periodLinks(r *http.Request, current string) []periodLink {
	names := []struct{ v, n string }{
		{"day", "Day"},
		{"week", "Week"},
		{"month", "Month"},
		{"year", "Year"},
		{"all_time", "All time"},
	}
	out := make([]periodLink, 0, len(names))
	for _, p := range names {
		out = append(out, periodLink{
			Name:   p.n,
			Value:  p.v,
			URL:    urlWith(r, "period", p.v, "page", ""),
			Active: p.v == current,
		})
	}
	return out
}

// artistLink is one artist of a list row, linked to its page.
type artistLink struct {
	Name string
	URL  string
}

// artistLinks turns the artists of an item into links. Track, listen and album
// lists show them this way; there is no plain subtitle left in those rows.
func artistLinks(a []models.SimpleArtist) []artistLink {
	out := make([]artistLink, 0, len(a))
	for _, v := range a {
		out = append(out, artistLink{Name: v.Name, URL: "/artist/" + itoa(v.ID)})
	}
	return out
}

func artistNames(a []models.SimpleArtist) string {
	names := ""
	for i, v := range a {
		if i > 0 {
			names += ", "
		}
		names += v.Name
	}
	return names
}

func itoa(v int32) string {
	return strconv.Itoa(int(v))
}

// barWidth converts a value into a percentage of max, with a 2% floor so that
// non-zero values stay visible.
func barWidth(v, max int64) int {
	if max <= 0 || v <= 0 {
		return 2
	}
	p := int(v * 100 / max)
	if p < 2 {
		return 2
	}
	return p
}

func atoi(s string) (int, error) {
	return strconv.Atoi(s)
}

func atoiSafe(s string) int {
	v, _ := strconv.Atoi(s)
	return v
}
