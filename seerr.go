package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

// Seerr's numbers, as Moonfin reads them.
const (
	mediaUnknown    = 1
	mediaPending    = 2
	mediaProcessing = 3
	mediaPartial    = 4
	mediaAvailable  = 5

	requestPending   = 1
	requestApproved  = 2
	requestDeclined  = 3
	requestFailed    = 4
	requestCompleted = 5

	permManageRequests = 16
	permRequest        = 32
	permAutoApprove    = 128
	permRequestView    = 16384
)

// obj is a JSON object of Seerr's.
type obj = map[string]any

var movieGenres = map[int]string{28: "Action", 12: "Adventure", 16: "Animation", 35: "Comedy", 80: "Crime",
	99: "Documentary", 18: "Drama", 10751: "Family", 14: "Fantasy", 36: "History", 27: "Horror", 10402: "Music",
	9648: "Mystery", 10749: "Romance", 878: "Science Fiction", 53: "Thriller", 10752: "War", 37: "Western"}

var showGenres = map[int]string{10759: "Action & Adventure", 16: "Animation", 35: "Comedy", 80: "Crime",
	99: "Documentary", 18: "Drama", 10751: "Family", 10762: "Kids", 9648: "Mystery", 10764: "Reality",
	10765: "Sci-Fi & Fantasy", 10768: "War & Politics", 37: "Western"}

func genresOf(kind string) map[int]string {
	if kind == "show" {
		return showGenres
	}
	return movieGenres
}

func genreID(kind, name string) int {
	for id, n := range genresOf(kind) {
		if strings.EqualFold(n, name) {
			return id
		}
	}
	return 0
}

func genreIDs(kind string, names []string) []int {
	out := []int{}
	for _, n := range names {
		if id := genreID(kind, n); id != 0 {
			out = append(out, id)
		}
	}
	return out
}

// Seerr says tv where HolyArrs says show.
func seerrType(kind string) string {
	if kind == "show" {
		return "tv"
	}
	return "movie"
}

func holyKind(mediaType string) string {
	if mediaType == "tv" {
		return "show"
	}
	return "movie"
}

// picture turns HolyArrs' full TMDB address into the bare path Seerr sends.
// A picture from anywhere else has no such path and stays a full address,
// which Moonfin also takes.
func picture(u string) any {
	if u == "" {
		return nil
	}
	if rest, ok := strings.CutPrefix(u, "https://image.tmdb.org/t/p/"); ok {
		if i := strings.IndexByte(rest, '/'); i > 0 {
			return rest[i:]
		}
	}
	return u
}

func text(s string) any {
	if s == "" {
		return nil
	}
	return s
}

func number(s string) int64 {
	n, _ := strconv.ParseInt(s, 10, 64)
	return n
}

// permissions gives only the rights Moonfin can use here. Seerr's admin
// bit is left out on purpose: it would offer 4K, problem reports and server
// settings, none of which this program answers.
func permissions(perms []string) int {
	n := 0
	if slices.Contains(perms, "ask") {
		n |= permRequest
	}
	if slices.Contains(perms, "approve") {
		n |= permManageRequests | permRequestView
	}
	if slices.Contains(perms, "auto_approve") && slices.Contains(perms, "auto_approve_shows") {
		n |= permAutoApprove
	}
	return n
}

func seerrUser(id int64, name, display string) obj {
	if display == "" {
		display = name
	}
	return obj{"id": id, "displayName": display, "username": name, "avatar": ""}
}

func seerrMe(me haMe) obj {
	u := seerrUser(me.ID, me.Name, "")
	u["permissions"] = permissions(me.Perms)
	u["settings"] = obj{}
	return u
}

// owned is what HolyArrs has of every title, by "movie:603" or "show:1399".
type owned map[string]string

func (o owned) status(kind, tmdb string, elsewhere bool, ask *haAskBrief) int {
	switch o[kind+":"+tmdb] {
	case "owned":
		return mediaAvailable
	case "partial":
		return mediaPartial
	}
	if elsewhere { // in the Jellyfin library without HolyArrs
		return mediaAvailable
	}
	switch o[kind+":"+tmdb] {
	case "downloading", "requested", "wanted":
		return mediaProcessing
	}
	if ask != nil {
		switch ask.State {
		case "asked":
			return mediaPending
		case "approved":
			return mediaProcessing
		}
	}
	return mediaUnknown
}

func mediaInfo(tmdb string, status int) obj {
	id := number(tmdb)
	return obj{"id": id, "tmdbId": id, "status": status, "status4k": mediaUnknown,
		"downloadStatus": []any{}, "downloadStatus4k": []any{}, "requests": []any{}, "seasons": []any{}}
}

func titled(o obj, kind, name, date string) obj {
	if kind == "show" {
		o["name"], o["firstAirDate"] = name, text(date)
	} else {
		o["title"], o["releaseDate"] = name, text(date)
	}
	return o
}

func yearText(y int) string {
	if y <= 0 {
		return ""
	}
	return strconv.Itoa(y)
}

// card is a title in a list. HolyArrs gives only its year, so that is all
// the date says.
func card(it haItem, own owned) obj {
	o := obj{"id": number(it.TMDBID), "mediaType": seerrType(it.Kind), "posterPath": picture(it.Poster),
		"backdropPath": picture(it.Backdrop), "overview": it.Overview, "originalLanguage": text(it.Lang),
		"genreIds": genreIDs(it.Kind, it.Genres), "adult": false}
	if st := own.status(it.Kind, it.TMDBID, len(it.OwnedOn) > 0, it.Ask); st != mediaUnknown {
		o["mediaInfo"] = mediaInfo(it.TMDBID, st)
	}
	if it.Score > 0 {
		o["voteAverage"], o["voteCount"] = it.Score, it.Votes
	}
	return titled(o, it.Kind, it.Name, yearText(it.Year))
}

func cards(items []haItem, own owned) []any {
	out := []any{}
	for _, it := range items {
		if number(it.TMDBID) > 0 {
			out = append(out, card(it, own))
		}
	}
	return out
}

func (f haFound) item(kind string) haItem {
	return haItem{TMDBID: f.IDs["tmdb"], Kind: kind, Name: f.Name, Year: f.Year, Poster: f.Poster, Backdrop: f.Backdrop,
		Overview: f.Overview, Genres: f.Genres, Lang: f.OriginalLanguage, TitleID: f.TitleID, OwnedOn: f.OwnedOn, Ask: f.Ask,
		Score: f.Score, Votes: f.Votes}
}

func page(results []any, n, pages int) obj {
	return obj{"page": n, "totalPages": pages, "totalResults": len(results), "results": results}
}

func requestStatus(a haAsk) int {
	switch a.State {
	case "asked":
		return requestPending
	case "turned_down":
		return requestDeclined
	case "available":
		return requestCompleted
	}
	if !a.Adding && (a.TitleID == nil || a.Problem != "") {
		return requestFailed
	}
	return requestApproved
}

// download turns HolyArrs' summed progress into one entry of a Radarr queue.
func download(a haAsk) []any {
	d := a.Download
	if d == nil {
		return []any{}
	}
	o := obj{"downloadId": fmt.Sprintf("holyarrs-%d", a.ID), "status": "downloading"}
	switch d.Phase {
	case "waiting":
		o["status"] = "queued"
	case "stalled":
		o["status"] = "warning"
	case "paused":
		o["status"] = "paused"
	case "waiting_to_import", "importing":
		o["status"] = "completed"
	case "needs_a_decision", "import_refused":
		o["status"], o["trackedDownloadState"] = "completed", "importBlocked"
	}
	if d.Size > 0 && d.SizeLeft != nil {
		o["size"], o["sizeLeft"] = d.Size, *d.SizeLeft
	}
	if d.ETA != nil && *d.ETA >= 0 {
		o["timeLeft"] = timeSpan(*d.ETA)
	}
	return []any{o}
}

// timeSpan writes seconds the way Radarr does: "hh:mm:ss", or
// "d.hh:mm:ss" from a day up.
func timeSpan(s int64) string {
	t := fmt.Sprintf("%02d:%02d:%02d", s/3600%24, s/60%60, s%60)
	if d := s / 86400; d > 0 {
		return fmt.Sprintf("%d.%s", d, t)
	}
	return t
}

func stamp(t *time.Time) any {
	if t == nil || t.IsZero() {
		return nil
	}
	return t.UTC().Format("2006-01-02T15:04:05.000Z")
}

// request is one ask as Seerr lists it. all are the show's season numbers,
// when known: an ask for the whole show names none itself.
func request(a haAsk, own owned, all []int) obj {
	st := requestStatus(a)
	media := own.status(a.Kind, a.TMDBID, a.State == "available", &haAskBrief{State: a.State})
	updated := &a.AskedAt
	for _, t := range []*time.Time{a.DecidedAt, a.AvailableAt} {
		if t != nil && t.After(*updated) {
			updated = t
		}
	}
	m := obj{"id": number(a.TMDBID), "mediaType": seerrType(a.Kind), "tmdbId": number(a.TMDBID), "status": media,
		"status4k": mediaUnknown, "downloadStatus": download(a), "downloadStatus4k": []any{},
		"posterPath": picture(a.Poster), "mediaAddedAt": stamp(a.AvailableAt)}
	year := 0
	if a.Year != nil {
		year = *a.Year
	}
	titled(m, a.Kind, a.Name, yearText(year))

	seasons, nums := []any{}, a.Seasons
	if a.Kind == "show" && len(nums) == 0 {
		nums = all
	}
	for _, n := range nums {
		seasons = append(seasons, obj{"id": a.ID*1000 + int64(n), "seasonNumber": n, "status": st})
	}
	o := obj{"id": a.ID, "status": st, "type": seerrType(a.Kind), "is4k": a.FourK, "media": m, "seasons": seasons,
		"seasonCount": len(seasons), "createdAt": stamp(&a.AskedAt), "updatedAt": stamp(updated),
		"requestedBy": seerrUser(a.AskedBy.ID, a.AskedBy.Name, a.AskedBy.DisplayName)}
	if a.DecidedBy != nil {
		o["modifiedBy"] = seerrUser(a.DecidedBy.ID, a.DecidedBy.Name, a.DecidedBy.DisplayName)
	}
	return o
}

func seasonStatus(s haSeason) int {
	switch {
	case s.InLibrary > 0 && s.InLibrary >= s.Aired:
		return mediaAvailable
	case s.InLibrary > 0:
		return mediaPartial
	case s.Downloading > 0 || s.Missing > 0 || s.Kept > 0:
		return mediaProcessing
	}
	return mediaUnknown
}

// details is a film's or show's own page.
func details(d haDetails, own owned, asks []haAsk, have []haSeason, ids map[string]string) obj {
	id := number(d.TMDBID)
	st := own.status(d.Kind, d.TMDBID, len(d.OwnedOn) > 0, d.Ask)
	mi := mediaInfo(d.TMDBID, st)

	nums := []int{}
	seasons := []any{}
	episodes := 0
	for _, s := range d.Seasons {
		if s.Number != 0 {
			nums = append(nums, s.Number)
			episodes += s.EpisodeCount
		}
		seasons = append(seasons, obj{"id": id*1000 + int64(s.Number), "seasonNumber": s.Number, "name": seasonName(s.Number),
			"episodeCount": s.EpisodeCount, "airDate": text(yearText(s.Year))})
	}

	reqs := []any{}
	for _, a := range asks {
		if a.Kind == d.Kind && a.TMDBID == d.TMDBID {
			reqs = append(reqs, request(a, own, nums))
			if dl := download(a); len(dl) > 0 {
				mi["downloadStatus"] = append(mi["downloadStatus"].([]any), dl...)
			}
		}
	}
	mi["requests"] = reqs
	parts := []any{}
	for _, s := range have {
		parts = append(parts, obj{"id": id*1000 + int64(s.Number), "seasonNumber": s.Number, "status": seasonStatus(s), "status4k": mediaUnknown})
	}
	mi["seasons"] = parts
	if n := number(ids["tvdb"]); n > 0 {
		mi["tvdbId"] = n
	}

	cast, crew := []any{}, []any{}
	for _, p := range d.People {
		pid := number(p.ID)
		if pid == 0 {
			continue
		}
		who := obj{"id": pid, "name": p.Name, "profilePath": picture(p.Profile)}
		switch p.Role {
		case "director":
			who["job"], who["department"] = "Director", "Directing"
			crew = append(crew, who)
		case "creator":
			who["job"], who["department"] = "Creator", "Writing"
			crew = append(crew, who)
		default:
			who["character"], who["order"] = p.Character, len(cast)
			cast = append(cast, who)
		}
	}
	genres := []any{}
	for _, n := range d.Genres {
		if g := genreID(d.Kind, n); g != 0 {
			genres = append(genres, obj{"id": g, "name": n})
		}
	}
	videos := []any{}
	for _, v := range d.Videos {
		videos = append(videos, obj{"site": "YouTube", "key": v.Key, "name": v.Name, "type": v.Type, "url": "https://www.youtube.com/watch?v=" + v.Key})
	}
	flat := []any{}
	for _, s := range d.Streaming {
		flat = append(flat, obj{"id": s.ID, "name": s.Name, "logoPath": picture(s.Logo)})
	}
	external := obj{"imdbId": text(ids["imdb"])}
	if n := number(ids["tvdb"]); n > 0 {
		external["tvdbId"] = n
	}

	lang := d.OriginalLanguage
	if lang == "" {
		lang = d.Lang
	}
	o := obj{"id": id, "mediaType": seerrType(d.Kind), "overview": d.Overview, "tagline": d.Tagline, "status": text(d.Status),
		"posterPath": picture(d.Poster), "backdropPath": picture(d.Backdrop), "originalLanguage": text(lang),
		"voteAverage": d.Score, "voteCount": d.Votes, "genres": genres, "keywords": []any{}, "relatedVideos": videos,
		"credits": obj{"cast": cast, "crew": crew}, "externalIds": external,
		"watchProviders": []any{obj{"iso_3166_1": region, "flatrate": flat}}, "mediaInfo": mi}

	date := yearText(d.Year)
	if d.Kind == "show" {
		if d.Dates != nil {
			if d.Dates.FirstAir != "" {
				date = d.Dates.FirstAir
			}
			o["lastAirDate"] = text(d.Dates.LastAir)
		}
		o["seasons"], o["numberOfSeasons"], o["numberOfEpisodes"] = seasons, len(nums), episodes
		o["networks"], o["episodeRunTime"] = []any{}, []int{}
		if d.EpisodeRuntime > 0 {
			o["episodeRunTime"] = []int{d.EpisodeRuntime}
		}
		o["contentRatings"] = obj{"results": []any{}}
		if d.Rating != "" {
			o["contentRatings"] = obj{"results": []any{obj{"iso_3166_1": "US", "rating": d.Rating}}}
		}
		o["originalName"] = orElse(d.OriginalTitle, d.Name)
		return titled(o, d.Kind, d.Name, date)
	}
	if d.Dates != nil {
		for _, v := range []string{d.Dates.Physical, d.Dates.Digital, d.Dates.Theaters} {
			if v != "" {
				date = v
			}
		}
	}
	o["runtime"], o["budget"], o["revenue"] = d.RuntimeMinutes, d.Budget, d.Revenue
	o["productionCompanies"], o["originalTitle"] = []any{}, orElse(d.OriginalTitle, d.Name)
	o["releases"] = obj{"results": []any{}}
	if d.Rating != "" {
		o["releases"] = obj{"results": []any{obj{"iso_3166_1": "US", "release_dates": []any{obj{"certification": d.Rating}}}}}
	}
	if c := d.Collection; c != nil && number(c.ID) > 0 {
		o["collection"] = obj{"id": number(c.ID), "name": c.Name}
	}
	return titled(o, d.Kind, d.Name, date)
}

func seasonName(n int) string {
	if n == 0 {
		return "Specials"
	}
	return fmt.Sprintf("Season %d", n)
}

// seasonPage is one season's own page.
func seasonPage(show int64, n int, s haSeasonPage) obj {
	eps := []any{}
	for _, e := range s.Episodes {
		eps = append(eps, obj{"id": show*1000000 + int64(n)*1000 + int64(e.Number), "seasonNumber": n, "episodeNumber": e.Number,
			"name": e.Name, "overview": e.Overview, "airDate": text(e.AirDay), "stillPath": picture(e.Still)})
	}
	return obj{"id": show*1000 + int64(n), "seasonNumber": n, "name": seasonName(n), "overview": "", "episodes": eps}
}

func orElse(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func quota(k haKindLimit, noLimit bool) obj {
	if noLimit || k.NoLimit || k.PerWeek == 0 {
		return obj{"used": k.Used, "restricted": false}
	}
	return obj{"days": 7, "limit": k.PerWeek, "used": k.Used, "remaining": k.Left, "restricted": k.Left <= 0}
}
