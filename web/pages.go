package web

import (
	"context"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/thenktor/raigeki/internal/catalog"
	"github.com/thenktor/raigeki/internal/db"
	"github.com/thenktor/raigeki/internal/logger"
	"github.com/thenktor/raigeki/internal/models"
	"github.com/thenktor/raigeki/internal/summary"
)

// ---------------------------------------------------------------------------
// shared view models
// ---------------------------------------------------------------------------

type statsView struct {
	Listens         int64
	TimeListened    int64
	Tracks          int64
	Albums          int64
	Artists         int64
	TracksPerArtist float64
	AlbumsPerArtist float64
}

type activityBar struct {
	Label string
	Count int64
	Width int
}

type activityView struct {
	Bars  []activityBar
	Max   int64
	Total int64
	Range string
}

type listenList struct {
	ID    string
	Title string
	Rows  []listenRow
	Empty string
	// PollURL, when set, makes the card ask the server for itself every few
	// seconds, so a playing track can appear in and vanish from the list
	// without a reload. The home page's recent list is the only user.
	PollURL string
	// Pager is nil where the list is not paged (the home page, album and track
	// pages show the most recent listens only).
	Pager *pager
}

// ---------------------------------------------------------------------------
// home
// ---------------------------------------------------------------------------

type homePage struct {
	base
	FirstActivity int64
	TotalListens  int64
	TotalArtists  int64
	Period        string
	Periods       []periodLink
	Artists       *itemList
	Albums        *itemList
	Tracks        *itemList
	RecentTracks  *listenList
}

// recentTracks builds the home page's recent list: the newest listens, and the
// track that is playing right now as the first row when there is one. The
// polling fragment for the card uses the same builder, so both agree.
func (s *Server) recentTracks(ctx context.Context, loc *time.Location) *listenList {
	list, _ := s.lastPlayed(ctx, loc, db.GetItemsOpts{Page: 1, Limit: 10, Timeframe: db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}})
	// the media pages keep "Last played"; the home page speaks of tracks
	list.ID = "recent-tracks"
	list.Title = "Recent tracks"
	list.PollURL = "/_/now-playing"
	if playing, ok := catalog.NowPlaying(ctx, s.store); ok {
		// the list is a history: the playing row goes on top and the dated rows
		// keep their place — except the listen the client has already sent for
		// this play, which would show one play twice until it ends
		list.Rows = append([]listenRow{newRecentTracksRow(playing)}, withoutThisPlay(list.Rows, playing)...)
	}
	return list
}

// withoutThisPlay hides the listen a client has already submitted for the play
// that is in progress. Clients send playing_now when a track starts and the
// listen itself half way through, so the same play would otherwise appear twice:
// live on top, with a timestamp underneath.
//
// The row is only hidden while the play lasts, not deleted: once the entry is
// gone — the track ended, or another one started — nothing represents that play
// any more, so the listen takes its place in the list.
//
// At most one row is hidden, the newest one that fits. A track played twice in a
// row puts two listens inside one track length: the listen of the play that just
// ended, sent right before the playing_now of the next one, and the listen of the
// running play. Both look the same from here, the older one is history the reader
// wants to keep, and no client sends more than one listen per play, so the newer
// one is the one to hide. The window keeps a play of the same track from hours
// ago out of the question.
func withoutThisPlay(rows []listenRow, playing *models.Track) []listenRow {
	since := time.Now().Add(-catalog.NowPlayingWindow(playing))
	hidden := -1
	for i, row := range rows {
		if !row.When.After(since) || !sameTrack(row, playing) {
			continue
		}
		if hidden == -1 || row.When.After(rows[hidden].When) {
			hidden = i
		}
	}
	if hidden == -1 {
		return rows
	}
	kept := make([]listenRow, 0, len(rows)-1)
	kept = append(kept, rows[:hidden]...)
	return append(kept, rows[hidden+1:]...)
}

// sameTrack compares a dated row with the track that is playing. Usually the id
// tells them apart, but a client that sends playing_now without a release name
// gets its track filed under a release named after the track, and the listen it
// sends later — with the release — lands on the track of the real release. Two
// ids, one play, so artist and title decide when the ids differ.
func sameTrack(row listenRow, playing *models.Track) bool {
	if row.TrackID == playing.ID {
		return true
	}
	if !strings.EqualFold(row.Track, playing.Title) || len(row.Artists) != len(playing.Artists) {
		return false
	}
	for _, a := range playing.Artists {
		found := false
		for _, rowArtist := range row.Artists {
			if strings.EqualFold(rowArtist.Name, a.Name) {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

func (s *Server) home(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)
	period := periodFromQuery(r)
	tf := timeframe(r, period)
	allTime := db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}

	first, _ := s.store.GetFirstListenUnix(ctx)

	// two counters for the line under the title; both answer from tracks.listen_count
	totalListens, err := s.store.CountListens(ctx, allTime)
	if err != nil {
		l.Err(err).Msg("web: home: count listens")
	}
	totalArtists, _ := s.store.CountArtists(ctx, allTime)

	page := homePage{
		base:          s.newBase(r, "Raigeki", "home"),
		FirstActivity: first,
		TotalListens:  totalListens,
		TotalArtists:  totalArtists,
		Period:        period,
		Periods:       periodLinks(r, period),
		Artists:       s.topArtists(ctx, tf, 5),
		Albums:        s.topAlbums(ctx, tf, 5),
		Tracks:        s.topTracks(ctx, tf, 5),
		RecentTracks:  s.recentTracks(ctx, loc),
	}
	s.renderPage(w, r, "home", "homeBody", page)
}

// statisticsPage holds the two blocks that are numbers only: the totals row and
// the activity chart.
type statisticsPage struct {
	base
	Stats    statsView
	Activity activityView
}

func (s *Server) statisticsPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)
	allTime := db.Timeframe{Period: db.PeriodAllTime, Timezone: loc}

	var stats statsView
	var err error
	stats.Listens, err = s.store.CountListens(ctx, allTime)
	if err != nil {
		l.Err(err).Msg("web: statistics: count listens")
	}
	stats.Tracks, _ = s.store.CountTracks(ctx, allTime)
	stats.Albums, _ = s.store.CountAlbums(ctx, allTime)
	stats.Artists, _ = s.store.CountArtists(ctx, allTime)
	stats.TimeListened, _ = s.store.CountTimeListened(ctx, allTime)
	if stats.Artists > 0 {
		stats.TracksPerArtist = float64(stats.Tracks) / float64(stats.Artists)
		stats.AlbumsPerArtist = float64(stats.Albums) / float64(stats.Artists)
	}

	page := statisticsPage{
		base:     s.newBase(r, "Statistics - Raigeki", "statistics"),
		Stats:    stats,
		Activity: s.activity(ctx, loc, db.ListenActivityOpts{Step: db.StepDay, Range: 30, Timezone: loc}),
	}
	s.renderPage(w, r, "statistics", "statisticsBody", page)
}

func (s *Server) activity(ctx context.Context, loc *time.Location, opts db.ListenActivityOpts) activityView {
	items, err := s.store.GetListenActivity(ctx, opts)
	if err != nil {
		return activityView{}
	}
	const days = 30
	bars := make([]activityBar, 0, len(items))
	var max, total int64
	for _, it := range items {
		if it.Listens > max {
			max = it.Listens
		}
		total += it.Listens
		bars = append(bars, activityBar{Label: it.Start.In(loc).Format("Jan 2"), Count: it.Listens})
	}
	for i := range bars {
		bars[i].Width = barWidth(bars[i].Count, max)
	}
	return activityView{Bars: bars, Max: max, Total: total, Range: "Last 30 days"}
}

func (s *Server) topArtists(ctx context.Context, tf db.Timeframe, limit int) *itemList {
	list := newItemList("top-artists", "Top Artists", "/chart/top/artists?period="+string(tf.Period))
	res, err := s.store.GetTopArtistsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: limit, Timeframe: tf})
	if err != nil {
		return list.finish()
	}
	list.Items = artistRows(res.Items)
	return list.finish()
}

func (s *Server) topAlbums(ctx context.Context, tf db.Timeframe, limit int) *itemList {
	list := newItemList("top-albums", "Top Albums", "/chart/top/albums?period="+string(tf.Period))
	res, err := s.store.GetTopAlbumsPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: limit, Timeframe: tf})
	if err != nil {
		return list.finish()
	}
	list.Items = albumRows(res.Items)
	return list.finish()
}

func (s *Server) topTracks(ctx context.Context, tf db.Timeframe, limit int) *itemList {
	list := newItemList("top-tracks", "Top Tracks", "/chart/top/tracks?period="+string(tf.Period))
	res, err := s.store.GetTopTracksPaginated(ctx, db.GetItemsOpts{Page: 1, Limit: limit, Timeframe: tf})
	if err != nil {
		return list.finish()
	}
	list.Items = trackRows(res.Items)
	return list.finish()
}

// lastPlayed returns the listen feed and the number of matches, so a caller can
// page through it.
func (s *Server) lastPlayed(ctx context.Context, loc *time.Location, opts db.GetItemsOpts) (*listenList, int64) {
	list := &listenList{ID: "last-played", Title: "Last played", Empty: "No listens yet"}
	res, err := s.store.GetListensPaginated(ctx, opts)
	if err != nil {
		return list, 0
	}
	list.Rows = listenRows(res.Items, loc)
	return list, res.TotalCount
}

// ---------------------------------------------------------------------------
// charts
// ---------------------------------------------------------------------------

type chartsPage struct {
	base
	Kind    string
	Label   string
	Period  string
	Periods []periodLink
	Items   []itemRow
	Pager   *pager
	Total   int64
}

var chartKinds = map[string]string{
	"albums":  "Top Albums",
	"artists": "Top Artists",
	"tracks":  "Top Tracks",
}

func (s *Server) chartsPage(w http.ResponseWriter, r *http.Request) {
	kind := chi.URLParam(r, "kind")
	label, ok := chartKinds[kind]
	if !ok {
		s.errorPage(w, r, http.StatusNotFound, "Unknown chart")
		return
	}
	s.renderPage(w, r, "charts", "chartsBody", s.chartsData(r, kind, label))
}

func (s *Server) chartsData(r *http.Request, kind, label string) chartsPage {
	ctx := r.Context()
	period := periodFromQuery(r)
	page := pageFromQuery(r)
	tf := timeframe(r, period)

	const limit = itemsPerPage
	opts := db.GetItemsOpts{Page: page, Limit: limit, Timeframe: tf}

	data := chartsPage{
		base:    s.newBase(r, label+" - Raigeki", "charts"),
		Kind:    kind,
		Label:   label,
		Period:  period,
		Periods: periodLinks(r, period),
	}

	var total int64
	switch kind {
	case "albums":
		res, err := s.store.GetTopAlbumsPaginated(ctx, opts)
		if err == nil {
			data.Items = albumRows(res.Items)
			total = res.TotalCount
		}
	case "artists":
		res, err := s.store.GetTopArtistsPaginated(ctx, opts)
		if err == nil {
			data.Items = artistRows(res.Items)
			total = res.TotalCount
		}
	case "tracks":
		res, err := s.store.GetTopTracksPaginated(ctx, opts)
		if err == nil {
			data.Items = trackRows(res.Items)
			total = res.TotalCount
		}
	}
	if data.Items != nil {
		m := maxRankCount(data.Items)
		for i := range data.Items {
			data.Items[i].BarWidth = barWidth(data.Items[i].Count, m)
		}
	}
	data.Total = total
	data.Pager = newPager(r, page, limit, total)
	return data
}

// ---------------------------------------------------------------------------
// listens
// ---------------------------------------------------------------------------

type listensPage struct {
	base
	Period  string
	Periods []periodLink
	Rows    []listenRow
	Pager   *pager
	Filter  string
}

func (s *Server) listensPage(w http.ResponseWriter, r *http.Request) {
	s.renderPage(w, r, "listens", "listensBody", s.listensData(r))
}

func (s *Server) listensData(r *http.Request) listensPage {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)
	period := periodFromQuery(r)
	page := pageFromQuery(r)
	tf := timeframe(r, period)

	opts := db.GetItemsOpts{Page: page, Limit: itemsPerPage * 2, Timeframe: tf}
	data := listensPage{
		base:    s.newBase(r, "Listens - Raigeki", "listens"),
		Period:  period,
		Periods: periodLinks(r, period),
	}
	if v := r.URL.Query().Get("artist_id"); v != "" {
		opts.ArtistID = atoiSafe(v)
		data.Filter = "Artist #" + v
	}
	if v := r.URL.Query().Get("album_id"); v != "" {
		opts.AlbumID = atoiSafe(v)
		data.Filter = "Album #" + v
	}
	if v := r.URL.Query().Get("track_id"); v != "" {
		opts.TrackID = atoiSafe(v)
		data.Filter = "Track #" + v
	}

	res, err := s.store.GetListensPaginated(ctx, opts)
	if err != nil {
		l.Err(err).Msg("web: listens")
		return data
	}
	data.Rows = listenRows(res.Items, loc)
	data.Pager = newPager(r, page, itemsPerPage*2, res.TotalCount)
	return data
}

// ---------------------------------------------------------------------------
// rewind
// ---------------------------------------------------------------------------

// rewindYear is one chip of the year selection.
type rewindYear struct {
	Value  int
	URL    string
	Active bool
}

// rewindMonth is one chip of the month filter below the year selection.
type rewindMonth struct {
	Value  int // 0 keeps the whole year
	Label  string
	URL    string
	Active bool
}

type rewindPage struct {
	base
	Year int
	// Period is what the page is about: "2005" or "June 2005".
	Period  string
	Years   []rewindYear
	Months  []rewindMonth
	Summary *summary.Summary
	Artists *itemList
	Albums  *itemList
	Tracks  *itemList
	Rows    []listenRow
	Pager   *pager
}

// rewindYears builds the year filter. The links carry the selected month, so
// switching the year keeps it.
func rewindYears(years []int, year, month int) []rewindYear {
	suffix := ""
	if month > 0 {
		suffix = "&month=" + itoa(int32(month))
	}
	out := make([]rewindYear, 0, len(years))
	for _, y := range years {
		out = append(out, rewindYear{
			Value:  y,
			URL:    "/rewind?year=" + itoa(int32(y)) + suffix,
			Active: y == year,
		})
	}
	return out
}

// rewindMonths builds the month filter: the whole year first, then January to
// December, each with the link that keeps the selected year.
func rewindMonths(year, month int) []rewindMonth {
	base := "/rewind?year=" + itoa(int32(year))
	months := make([]rewindMonth, 0, 13)
	months = append(months, rewindMonth{
		Value:  0,
		Label:  "Whole year",
		URL:    base,
		Active: month == 0,
	})
	for m := 1; m <= 12; m++ {
		months = append(months, rewindMonth{
			Value:  m,
			Label:  time.Month(m).String()[:3],
			URL:    base + "&month=" + itoa(int32(m)),
			Active: m == month,
		})
	}
	return months
}

func (s *Server) rewindPage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	l := logger.FromContext(ctx)
	loc := tz(r)

	year := time.Now().In(loc).Year()
	if v, err := atoi(r.URL.Query().Get("year")); err == nil && v > 1970 {
		year = v
	}
	month := 0
	if v, err := atoi(r.URL.Query().Get("month")); err == nil && v >= 1 && v <= 12 {
		month = v
	}

	// A month narrows the year down to that month; 0 is the whole year.
	tf := db.Timeframe{Year: year, Month: month, Timezone: loc}
	period := itoa(int32(year))
	if month > 0 {
		period = time.Month(month).String() + " " + period
	}
	sm, err := summary.GenerateSummary(ctx, s.store, 1, tf, "Your "+period+" in review")
	if err != nil {
		l.Err(err).Msg("web: rewind summary")
		s.errorPage(w, r, http.StatusInternalServerError, "Could not build your rewind")
		return
	}

	// Offer every year that actually has listens, not just a fixed window.
	years, err := s.store.GetListenYears(ctx, loc)
	if err != nil {
		l.Err(err).Msg("web: rewind: listen years")
		years = nil
	}
	selected := false
	for _, y := range years {
		if y == year {
			selected = true
			break
		}
	}
	if !selected {
		// keep an explicitly requested year selectable
		years = append(years, year)
		sort.Sort(sort.Reverse(sort.IntSlice(years)))
	}
	if len(years) == 0 {
		years = []int{year}
	}

	const listensPerPage = itemsPerPage * 2
	pageNr := pageFromQuery(r)
	listens, err := s.store.GetListensPaginated(ctx, db.GetItemsOpts{
		Page:      pageNr,
		Limit:     listensPerPage,
		Timeframe: tf,
	})
	if err != nil {
		l.Err(err).Msg("web: rewind: listens")
	}

	page := rewindPage{
		base:    s.newBase(r, "Rewind - Raigeki", "rewind"),
		Year:    year,
		Period:  period,
		Years:   rewindYears(years, year, month),
		Months:  rewindMonths(year, month),
		Summary: sm,
		Artists: &itemList{Title: "Top Artists", Items: artistRows(sm.TopArtists)},
		Albums:  &itemList{Title: "Top Albums", Items: albumRows(sm.TopAlbums)},
		Tracks:  &itemList{Title: "Top Tracks", Items: trackRows(sm.TopTracks)},
	}
	page.Artists.finish()
	page.Albums.finish()
	page.Tracks.finish()
	if listens != nil {
		page.Rows = listenRows(listens.Items, loc)
		page.Pager = newPager(r, pageNr, listensPerPage, listens.TotalCount)
	}
	s.renderPage(w, r, "rewind", "rewindBody", page)
}
