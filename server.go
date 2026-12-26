package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	sessionCookie = "connect.sid"
	// region is where streaming services are looked up.
	region = "US"
	// version is the Seerr release whose answers this follows.
	version = "3.0.0"
)

type server struct {
	ha     *holyArrs
	device string
	// jellyfinUser is the Jellyfin account of whoever made the key.
	jellyfinUser string

	mu sync.Mutex
	// collections remembers one film of each collection seen on a film's
	// page, since HolyArrs reads a collection only through its films.
	collections map[int64]string
	// ids remembers the other sites' numbers of shows already looked up.
	ids map[string]map[string]string
}

func newServer(ha *holyArrs, device, jellyfinUser string) http.Handler {
	s := &server{ha: ha, device: device, jellyfinUser: jellyfinUser, collections: map[int64]string{}, ids: map[string]map[string]string{}}
	m := http.NewServeMux()
	open := func(pattern string, f http.HandlerFunc) { m.HandleFunc(pattern, f) }
	auth := func(pattern string, f func(http.ResponseWriter, *http.Request, string)) {
		m.HandleFunc(pattern, func(w http.ResponseWriter, r *http.Request) {
			token := tokenOf(r)
			if token == "" {
				// Seerr says 403 to a caller without a session.
				refuse(w, http.StatusForbidden, "You do not have permission to access this endpoint")
				return
			}
			f(w, r, token)
		})
	}
	fixed := func(v any) func(http.ResponseWriter, *http.Request, string) {
		return func(w http.ResponseWriter, _ *http.Request, _ string) { answer(w, http.StatusOK, v) }
	}

	open("GET /api/v1/status", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, obj{"version": version, "commitTag": "holyarrs", "updateAvailable": false})
	})
	open("GET /api/v1/settings/public", func(w http.ResponseWriter, _ *http.Request) {
		answer(w, http.StatusOK, obj{"initialized": true, "applicationTitle": "HolyArrs", "localLogin": true, "mediaServerLogin": true,
			"mediaServerType": 2, "movie4kEnabled": false, "series4kEnabled": false, "partialRequestsEnabled": true,
			"hideAvailable": false, "enableSpecialEpisodes": false, "discoverRegion": "", "originalLanguage": ""})
	})
	open("POST /api/v1/auth/jellyfin", s.signIn("/auth/media-server/jellyfin"))
	open("POST /api/v1/auth/local", s.signIn("/auth/login"))
	open("POST /api/v1/auth/logout", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Path: "/", MaxAge: -1, HttpOnly: true})
		answer(w, http.StatusOK, obj{"status": "ok"})
	})
	auth("GET /api/v1/auth/me", s.me)

	auth("GET /api/v1/discover/trending", s.row("trending", ""))
	auth("GET /api/v1/discover/movies", s.browse("movie"))
	auth("GET /api/v1/discover/tv", s.browse("show"))
	auth("GET /api/v1/discover/movies/upcoming", s.row("upcoming", "movie"))
	auth("GET /api/v1/discover/tv/upcoming", s.row("upcoming", "show"))
	auth("GET /api/v1/discover/genreslider/movie", fixed(genreList("movie")))
	auth("GET /api/v1/discover/genreslider/tv", fixed(genreList("show")))
	auth("GET /api/v1/search", s.search)

	auth("GET /api/v1/movie/{id}", s.details("movie"))
	auth("GET /api/v1/tv/{id}", s.details("show"))
	auth("GET /api/v1/movie/{id}/recommendations", s.similar("movie"))
	auth("GET /api/v1/tv/{id}/recommendations", s.similar("show"))
	auth("GET /api/v1/collection/{id}", s.collection)
	auth("GET /api/v1/person/{id}", s.person)
	auth("GET /api/v1/person/{id}/combined_credits", s.credits)

	auth("GET /api/v1/request", s.requests)
	auth("POST /api/v1/request", s.makeRequest)
	auth("GET /api/v1/request/count", s.requestCount)
	auth("GET /api/v1/request/{id}", s.oneRequest)
	auth("DELETE /api/v1/request/{id}", s.cancelRequest)
	auth("POST /api/v1/request/{id}/approve", s.decide("approve"))
	auth("POST /api/v1/request/{id}/decline", s.decide("turn-down"))
	auth("GET /api/v1/user/{id}/quota", s.quota)

	// Only Jellyfin Enhanced asks for these.
	auth("GET /api/v1/user", s.users)
	auth("GET /api/v1/tv/{id}/season/{number}", s.season)
	auth("GET /api/v1/genres/movie", fixed(genreList("movie")))
	auth("GET /api/v1/genres/tv", fixed(genreList("show")))
	auth("GET /api/v1/settings/main", fixed(obj{"partialRequestsEnabled": true, "enableSpecialEpisodes": false, "streamingRegion": region}))
	auth("GET /api/v1/user/{id}/settings/main", fixed(obj{}))
	auth("GET /api/v1/certifications/{kind}", fixed(obj{"certifications": obj{}}))

	// Things HolyArrs has no counterpart for, or that this version leaves
	// out. An empty list keeps Moonfin's screens working.
	none := page([]any{}, 1, 1)
	noRows := obj{"pageInfo": obj{"page": 1, "pages": 1, "pageSize": 20, "results": 0}, "results": []any{}}
	for _, p := range []string{"movie/{id}/similar", "tv/{id}/similar", "discover/watchlist", "search/keyword", "search/company"} {
		auth("GET /api/v1/"+p, fixed(none))
	}
	for _, p := range []string{"media", "issue"} {
		auth("GET /api/v1/"+p, fixed(noRows))
	}
	for _, p := range []string{"service/radarr", "service/sonarr", "settings/radarr", "settings/sonarr", "settings/discover", "languages", "regions",
		"overrideRule", "watchproviders/movies", "watchproviders/tv"} {
		auth("GET /api/v1/"+p, fixed([]any{}))
	}
	auth("GET /api/v1/issue/count", fixed(obj{"total": 0, "video": 0, "audio": 0, "subtitles": 0, "others": 0, "open": 0, "closed": 0}))

	m.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		refuse(w, http.StatusNotFound, "HolyArrs has nothing for this yet")
	})
	return logged(m)
}

// logged notes refusals and failures: never a query, a cookie or a body.
func logged(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rec := &recorder{ResponseWriter: w, code: http.StatusOK}
		start := time.Now()
		next.ServeHTTP(rec, r)
		// Moonbase asks auth/me without a session before every change.
		if rec.code >= 400 && !(rec.code == http.StatusForbidden && r.URL.Path == "/api/v1/auth/me") {
			log.Printf("%s %q -> %d in %s", r.Method, r.URL.Path, rec.code, time.Since(start).Round(time.Millisecond))
		}
	})
}

type recorder struct {
	http.ResponseWriter
	code int
}

func (r *recorder) WriteHeader(code int) {
	r.code = code
	r.ResponseWriter.WriteHeader(code)
}

func answer(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func refuse(w http.ResponseWriter, code int, message string) {
	answer(w, code, obj{"message": message})
}

// fail passes on why HolyArrs refused, with the status Moonfin expects.
func fail(w http.ResponseWriter, err error) {
	var e *haError
	if !errors.As(err, &e) {
		// The address in Go's own error holds what the person searched for.
		if u, ok := errors.AsType[*url.Error](err); ok {
			err = u.Err
		}
		log.Printf("HolyArrs did not answer: %v", err)
		refuse(w, http.StatusBadGateway, "HolyArrs did not answer")
		return
	}
	switch {
	case e.Status == http.StatusUnauthorized:
		refuse(w, http.StatusForbidden, "The HolyArrs sign-in has ended")
	case e.Status >= 500:
		refuse(w, http.StatusBadGateway, e.Message)
	default:
		refuse(w, e.Status, e.Message)
	}
}

// tokenOf reads the HolyArrs app sign-in this program handed out as its
// session cookie, or else the one made with the "key" command, in the header
// where Seerr takes its API key. Anything else never reaches HolyArrs.
func tokenOf(r *http.Request) string {
	if c, err := r.Cookie(sessionCookie); err == nil {
		return appSignIn(c.Value)
	}
	return appSignIn(r.Header.Get("X-Api-Key"))
}

func appSignIn(s string) string {
	if !strings.HasPrefix(s, "hak_") || len(s) > 200 {
		return ""
	}
	return s
}

func (s *server) signIn(path string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Username string `json:"username"`
			Email    string `json:"email"` // Seerr's own accounts sign in by email
			Password string `json:"password"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10)).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, "send a name and password")
			return
		}
		token, me, err := s.ha.signIn(r.Context(), path, strings.TrimSpace(orElse(body.Username, body.Email)), body.Password, s.device)
		var e *haError
		switch {
		case errors.Is(err, errTwoFactor):
			log.Printf("sign-in refused: %v", err)
			refuse(w, http.StatusForbidden, err.Error())
			return
		case errors.As(err, &e) && e.Status == http.StatusForbidden && me.ID != 0:
			// HolyArrs wants a person's own password when they have one.
			log.Printf("sign-in refused: this person has a HolyArrs password; choose Local in Moonfin and use that one")
			refuse(w, http.StatusForbidden, "Choose Local and sign in with your HolyArrs name and password")
			return
		case errors.As(err, &e):
			log.Printf("sign-in refused by HolyArrs: %v", err)
			refuse(w, e.Status, e.Message)
			return
		case err != nil:
			fail(w, err)
			return
		}
		http.SetCookie(w, &http.Cookie{Name: sessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode})
		answer(w, http.StatusOK, seerrMe(me))
	}
}

func (s *server) me(w http.ResponseWriter, r *http.Request, token string) {
	me, err := s.whoIs(r.Context(), token)
	if err != nil {
		fail(w, err)
		return
	}
	answer(w, http.StatusOK, seerrMe(me))
}

// users is Seerr's list of people, which Jellyfin Enhanced searches for
// whoever is using Jellyfin. It holds only the owner of the key: HolyArrs
// takes every request made with a key as theirs, so nobody else may match.
func (s *server) users(w http.ResponseWriter, r *http.Request, token string) {
	me, err := s.whoIs(r.Context(), token)
	if statusOf(err) == http.StatusUnauthorized {
		refuse(w, http.StatusUnauthorized, "HolyArrs did not accept this key; make one with the key command")
		return
	}
	if err != nil {
		fail(w, err)
		return
	}
	u := seerrMe(me)
	u["jellyfinUserId"] = text(s.jellyfinUser)
	if s.jellyfinUser == "" {
		log.Print("JELLYFIN_USER_ID is not set, so Jellyfin Enhanced can't tell whose key this is")
	}
	answer(w, http.StatusOK, obj{"pageInfo": obj{"page": 1, "pages": 1, "pageSize": 1, "results": 1}, "results": []any{u}})
}

func (s *server) whoIs(ctx context.Context, token string) (haMe, error) {
	var me haMe
	err := s.ha.call(ctx, token, http.MethodGet, "/auth/me", nil, &me)
	return me, err
}

func (s *server) get(ctx context.Context, token, path string, out any) error {
	return s.ha.call(ctx, token, http.MethodGet, path, nil, out)
}

func (s *server) owned(ctx context.Context, token string) (owned, error) {
	var got struct {
		Items []haOwned `json:"items"`
	}
	if err := s.get(ctx, token, "/titles/owned", &got); err != nil {
		return nil, err
	}
	out := owned{}
	for _, it := range got.Items {
		if it.TMDB != "" {
			out[it.Kind+":"+it.TMDB] = it.State
		}
	}
	return out, nil
}

// both runs jobs side by side and returns the first error by order.
func both(jobs ...func() error) error {
	errs := make([]error, len(jobs))
	var wg sync.WaitGroup
	for i, j := range jobs {
		wg.Go(func() { errs[i] = j() })
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return err
		}
	}
	return nil
}

func pageOf(r *http.Request) int {
	n, _ := strconv.Atoi(r.URL.Query().Get("page"))
	return min(max(n, 1), 500)
}

// row is one of HolyArrs' ready-made lists. They have a single page.
func (s *server) row(name, kind string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		n := pageOf(r)
		if n > 1 {
			answer(w, http.StatusOK, page([]any{}, n, 1))
			return
		}
		var got struct {
			Items []haItem `json:"items"`
		}
		var own owned
		q := url.Values{"row": {name}}
		if kind != "" {
			q.Set("kind", kind)
		}
		err := both(
			func() error { return s.get(r.Context(), token, "/discover?"+q.Encode(), &got) },
			func() (err error) { own, err = s.owned(r.Context(), token); return })
		if err != nil {
			fail(w, err)
			return
		}
		answer(w, http.StatusOK, page(cards(got.Items, own), 1, 1))
	}
}

// browse is the full, filtered catalogue.
func (s *server) browse(kind string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		n := pageOf(r)
		q, ok := catalogQuery(kind, r.URL.Query())
		if !ok { // a filter HolyArrs lacks: nothing beats unrelated titles
			answer(w, http.StatusOK, page([]any{}, n, 1))
			return
		}
		q.Set("page", strconv.Itoa(n))
		var got struct {
			Items []haItem `json:"items"`
			Next  int      `json:"next"`
		}
		var own owned
		err := both(
			func() error { return s.get(r.Context(), token, "/explore/catalog?"+q.Encode(), &got) },
			func() (err error) { own, err = s.owned(r.Context(), token); return })
		if err != nil {
			fail(w, err)
			return
		}
		pages := n
		if got.Next > 0 {
			pages = max(got.Next, n+1)
		}
		answer(w, http.StatusOK, page(cards(got.Items, own), n, pages))
	}
}

func catalogQuery(kind string, in url.Values) (url.Values, bool) {
	for _, k := range []string{"studio", "network", "keywords", "status", "withRuntimeGte", "withRuntimeLte"} {
		if in.Get(k) != "" {
			return nil, false
		}
	}
	q := url.Values{"type": {"movies"}}
	from, to := "primaryReleaseDateGte", "primaryReleaseDateLte"
	if kind == "show" {
		q.Set("type", "shows")
		from, to = "firstAirDateGte", "firstAirDateLte"
	}
	switch by := in.Get("sortBy"); {
	case strings.HasPrefix(by, "vote_average"):
		q.Set("sort", "score")
	case strings.HasPrefix(by, "primary_release_date"), strings.HasPrefix(by, "first_air_date"), strings.HasPrefix(by, "release_date"):
		q.Set("sort", "newest")
	default:
		q.Set("sort", "popular")
	}
	if g := in.Get("genre"); g != "" {
		for _, id := range strings.Split(g, ",") {
			if n, err := strconv.Atoi(id); err != nil || genresOf(kind)[n] == "" {
				return nil, false
			}
		}
		q.Set("with", g)
	}
	for k, v := range map[string]string{"from": in.Get(from), "to": in.Get(to)} {
		if v != "" {
			q.Set(k, v[:min(len(v), 10)])
		}
	}
	if v, err := strconv.ParseFloat(in.Get("voteAverageGte"), 64); err == nil && v > 0 && v <= 10 {
		q.Set("min", strconv.FormatFloat(float64(int(v*2))/2, 'f', -1, 64)) // HolyArrs takes half points
	}
	if v, err := strconv.Atoi(in.Get("voteCountGte")); err == nil && v > 0 {
		q.Set("votes", strconv.Itoa(min(v, 100000)))
	}
	if v := in.Get("language"); v != "" {
		q.Set("lang", strings.ReplaceAll(v, "|", ","))
	}
	if v := in.Get("watchProviders"); v != "" && in.Get("watchRegion") != "" {
		q.Set("services", v)
		q.Set("region", in.Get("watchRegion"))
	}
	return q, true
}

func genreList(kind string) []any {
	ids := []int{}
	for id := range genresOf(kind) {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b int) int { return strings.Compare(genresOf(kind)[a], genresOf(kind)[b]) })
	out := []any{}
	for _, id := range ids {
		out = append(out, obj{"id": id, "name": genresOf(kind)[id], "backdrops": []any{}})
	}
	return out
}

func (s *server) search(w http.ResponseWriter, r *http.Request, token string) {
	n, term := pageOf(r), strings.TrimSpace(r.URL.Query().Get("query"))
	if n > 1 || term == "" {
		answer(w, http.StatusOK, page([]any{}, n, 1))
		return
	}
	if len(term) > 200 {
		refuse(w, http.StatusBadRequest, "That search is too long")
		return
	}
	var films, shows []haFound
	var filmErr, showErr error
	var own owned
	q := url.Values{"term": {term}}.Encode()
	err := both(
		func() error { films, filmErr = s.lookup(r.Context(), token, "/titles/lookup?"+q); return nil },
		func() error {
			shows, showErr = s.lookup(r.Context(), token, "/shows/lookup?source=tmdb&"+q)
			return nil
		},
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	// One kind may be switched off in HolyArrs; the other still answers.
	if err == nil && filmErr != nil && showErr != nil {
		err = filmErr
	}
	if err != nil {
		fail(w, err)
		return
	}
	items := []haItem{}
	for i := range max(len(films), len(shows)) {
		if i < len(films) {
			items = append(items, films[i].item("movie"))
		}
		if i < len(shows) {
			items = append(items, shows[i].item("show"))
		}
	}
	// Exact names first: the two lists come without a shared ranking.
	slices.SortStableFunc(items, func(a, b haItem) int {
		x, y := strings.EqualFold(a.Name, term), strings.EqualFold(b.Name, term)
		switch {
		case x && !y:
			return -1
		case y && !x:
			return 1
		}
		return 0
	})
	answer(w, http.StatusOK, page(cards(items, own), 1, 1))
}

func (s *server) lookup(ctx context.Context, token, path string) ([]haFound, error) {
	var raw json.RawMessage
	if err := s.get(ctx, token, path, &raw); err != nil {
		return nil, err
	}
	return foundList(raw)
}

// foundList reads a list of hits, bare or as the only list in an object.
func foundList(raw json.RawMessage) ([]haFound, error) {
	var list []haFound
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	var in map[string]json.RawMessage
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	for _, k := range []string{"results", "titles", "shows", "movies"} {
		if v, ok := in[k]; ok {
			return list, json.Unmarshal(v, &list)
		}
	}
	return nil, errors.New("no list in HolyArrs' search answer")
}

func idOf(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := r.PathValue("id")
	if n := number(id); n <= 0 || strconv.FormatInt(n, 10) != id {
		refuse(w, http.StatusNotFound, "Not found")
		return "", false
	}
	return id, true
}

func (s *server) read(ctx context.Context, token, kind, id string) (haDetails, error) {
	var d haDetails
	err := s.get(ctx, token, "/metadata/"+kind+"/"+id+"?region="+region, &d)
	d.Kind, d.TMDBID = kind, id
	if err == nil && d.Collection != nil && number(d.Collection.ID) > 0 {
		s.mu.Lock()
		if len(s.collections) > 5000 {
			clear(s.collections)
		}
		s.collections[number(d.Collection.ID)] = id
		s.mu.Unlock()
	}
	return d, err
}

func (s *server) details(kind string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		id, ok := idOf(w, r)
		if !ok {
			return
		}
		ctx := r.Context()
		var d haDetails
		var own owned
		var asks []haAsk
		ids := map[string]string{}
		err := both(
			func() (err error) { d, err = s.read(ctx, token, kind, id); return },
			func() (err error) { own, err = s.owned(ctx, token); return },
			func() (err error) { asks, err = s.asks(ctx, token, url.Values{"kind": {kind}}); return },
			func() error {
				if kind == "show" {
					ids = s.showIDs(ctx, token, id)
				}
				return nil
			})
		if err != nil {
			fail(w, err)
			return
		}
		var have struct {
			Seasons []haSeason `json:"seasons"`
		}
		if kind == "show" && d.TitleID != 0 {
			if err := s.get(ctx, token, "/titles/"+strconv.FormatInt(d.TitleID, 10)+"/seasons", &have); err != nil && statusOf(err) != http.StatusNotFound {
				fail(w, err)
				return
			}
		}
		answer(w, http.StatusOK, details(d, own, asks, have.Seasons, ids))
	}
}

// season is one season's episodes.
func (s *server) season(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	n, err := strconv.Atoi(r.PathValue("number"))
	if err != nil || n < 0 {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	var got haSeasonPage
	if err := s.get(r.Context(), token, "/metadata/show/"+id+"/seasons/"+strconv.Itoa(n), &got); err != nil {
		fail(w, err)
		return
	}
	answer(w, http.StatusOK, seasonPage(number(id), n, got))
}

// showIDs finds a show's TVDB and IMDb numbers. They save Moonfin a question
// it would otherwise ask, but the page works without them, so a slow first
// lookup is not waited for.
func (s *server) showIDs(ctx context.Context, token, id string) map[string]string {
	s.mu.Lock()
	known := s.ids[id]
	s.mu.Unlock()
	if known != nil {
		return known
	}
	found := make(chan map[string]string, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 20*time.Second)
		defer cancel()
		var ids map[string]string
		if hit, err := s.lookup(ctx, token, "/shows/lookup?source=tmdb&term=tmdb%3A"+id); err == nil && len(hit) == 1 {
			ids = hit[0].IDs
			s.mu.Lock()
			if len(s.ids) > 5000 {
				clear(s.ids)
			}
			s.ids[id] = ids
			s.mu.Unlock()
		}
		found <- ids
	}()
	select {
	case ids := <-found:
		return ids
	case <-time.After(time.Second):
		return nil
	}
}

func (s *server) similar(kind string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		id, ok := idOf(w, r)
		if !ok {
			return
		}
		if n := pageOf(r); n > 1 {
			answer(w, http.StatusOK, page([]any{}, n, 1))
			return
		}
		var d haDetails
		var own owned
		err := both(
			func() (err error) { d, err = s.read(r.Context(), token, kind, id); return },
			func() (err error) { own, err = s.owned(r.Context(), token); return })
		if err != nil {
			fail(w, err)
			return
		}
		answer(w, http.StatusOK, page(cards(d.Similar, own), 1, 1))
	}
}

func (s *server) collection(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	film := s.collections[number(id)]
	s.mu.Unlock()
	if film == "" {
		refuse(w, http.StatusNotFound, "Open one of the collection's films first")
		return
	}
	var d haDetails
	var own owned
	err := both(
		func() (err error) { d, err = s.read(r.Context(), token, "movie", film); return },
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	if err != nil {
		fail(w, err)
		return
	}
	if d.Collection == nil || d.Collection.ID != id {
		refuse(w, http.StatusNotFound, "Not found")
		return
	}
	answer(w, http.StatusOK, obj{"id": number(id), "name": d.Collection.Name, "overview": "",
		"posterPath": nil, "backdropPath": picture(d.Backdrop), "parts": cards(d.Collection.Parts, own)})
}

type haPersonPage struct {
	Person struct {
		Name       string `json:"name"`
		Department string `json:"department"`
		Biography  string `json:"biography"`
		Birthday   string `json:"birthday"`
		Deathday   string `json:"deathday"`
		Birthplace string `json:"birthplace"`
		Profile    string `json:"profile"`
	} `json:"person"`
	Movies []haFound `json:"movies"`
}

func (s *server) person(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	var p haPersonPage
	if err := s.get(r.Context(), token, "/people/"+id+"?page_size=1", &p); err != nil {
		fail(w, err)
		return
	}
	answer(w, http.StatusOK, obj{"id": number(id), "name": p.Person.Name, "biography": p.Person.Biography, "birthday": text(p.Person.Birthday),
		"deathday": text(p.Person.Deathday), "placeOfBirth": text(p.Person.Birthplace), "profilePath": picture(p.Person.Profile),
		"knownForDepartment": text(p.Person.Department)})
}

// credits are a person's films; HolyArrs does not list their shows.
func (s *server) credits(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	var p haPersonPage
	var own owned
	err := both(
		func() error { return s.get(r.Context(), token, "/people/"+id+"?page_size=100", &p) },
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	if err != nil {
		fail(w, err)
		return
	}
	cast, crew := []any{}, []any{}
	for _, f := range p.Movies {
		if number(f.IDs["tmdb"]) == 0 {
			continue
		}
		for _, role := range f.Roles {
			c := card(f.item("movie"), own)
			c["voteAverage"], c["voteCount"], c["popularity"] = f.Score, f.Votes, f.Popularity
			if strings.EqualFold(role, "actor") || strings.EqualFold(role, "acting") {
				c["character"] = strings.Join(f.Characters, " / ")
				cast = append(cast, c)
			} else {
				c["job"] = strings.ToUpper(role[:min(1, len(role))]) + role[min(1, len(role)):]
				crew = append(crew, c)
			}
		}
	}
	answer(w, http.StatusOK, obj{"id": number(id), "cast": cast, "crew": crew})
}

// asks reads every request the person may see; music has no place in Seerr.
func (s *server) asks(ctx context.Context, token string, q url.Values) ([]haAsk, error) {
	const size = 200
	out := []haAsk{}
	for off := 0; off < 5000; off += size {
		var got struct {
			Asks []haAsk `json:"asks"`
		}
		q.Set("limit", strconv.Itoa(size))
		q.Set("offset", strconv.Itoa(off))
		if err := s.get(ctx, token, "/asks?"+q.Encode(), &got); err != nil {
			return nil, err
		}
		for _, a := range got.Asks {
			if (a.Kind == "movie" || a.Kind == "show") && number(a.TMDBID) > 0 {
				out = append(out, a)
			}
		}
		if len(got.Asks) < size {
			break
		}
	}
	return out, nil
}

func fits(filter string, a haAsk, media int) bool {
	st := requestStatus(a)
	switch filter {
	case "pending":
		return st == requestPending
	case "approved":
		return st == requestApproved
	case "processing", "unavailable":
		return st == requestApproved && media != mediaAvailable
	case "available", "completed":
		return st == requestCompleted || (st == requestApproved && media == mediaAvailable)
	case "failed":
		return st == requestFailed
	case "declined":
		return st == requestDeclined
	case "deleted":
		return false
	}
	return true
}

func (s *server) requests(w http.ResponseWriter, r *http.Request, token string) {
	var asks []haAsk
	var own owned
	err := both(
		func() (err error) { asks, err = s.asks(r.Context(), token, url.Values{}); return },
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	if err != nil {
		fail(w, err)
		return
	}
	q := r.URL.Query()
	filter, by := q.Get("filter"), number(q.Get("requestedBy"))
	rows := []obj{}
	for _, a := range asks {
		o := request(a, own, nil)
		if (by == 0 || a.AskedBy.ID == by) && fits(filter, a, o["media"].(obj)["status"].(int)) &&
			(q.Get("mediaType") == "" || q.Get("mediaType") == "all" || q.Get("mediaType") == seerrType(a.Kind)) {
			rows = append(rows, o)
		}
	}
	key := "createdAt"
	if q.Get("sort") == "modified" {
		key = "updatedAt"
	}
	slices.SortStableFunc(rows, func(a, b obj) int {
		x, _ := a[key].(string)
		y, _ := b[key].(string)
		if q.Get("sortDirection") == "asc" {
			return strings.Compare(x, y)
		}
		return strings.Compare(y, x) // newest first
	})
	take, err := strconv.Atoi(q.Get("take"))
	if err != nil || take <= 0 {
		take = 10
	}
	skip, _ := strconv.Atoi(q.Get("skip"))
	skip = max(skip, 0)
	total := len(rows)
	rows = rows[min(skip, total):]
	rows = rows[:min(take, len(rows))]
	answer(w, http.StatusOK, obj{"pageInfo": obj{"page": skip/take + 1, "pages": (total + take - 1) / take, "pageSize": take, "results": total}, "results": rows})
}

func (s *server) requestCount(w http.ResponseWriter, r *http.Request, token string) {
	var asks []haAsk
	var own owned
	err := both(
		func() (err error) { asks, err = s.asks(r.Context(), token, url.Values{}); return },
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	if err != nil {
		fail(w, err)
		return
	}
	n := map[string]int{"total": len(asks), "movie": 0, "tv": 0}
	for _, k := range []string{"pending", "approved", "declined", "processing", "available", "completed"} {
		n[k] = 0
		for _, a := range asks {
			if fits(k, a, request(a, own, nil)["media"].(obj)["status"].(int)) {
				n[k]++
			}
		}
	}
	for _, a := range asks {
		n[seerrType(a.Kind)]++
	}
	answer(w, http.StatusOK, n)
}

func (s *server) oneRequest(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	var a haAsk
	var own owned
	err := both(
		func() error { return s.get(r.Context(), token, "/asks/"+id, &a) },
		func() (err error) { own, err = s.owned(r.Context(), token); return })
	if err != nil {
		fail(w, err)
		return
	}
	answer(w, http.StatusOK, request(a, own, nil))
}

func (s *server) makeRequest(w http.ResponseWriter, r *http.Request, token string) {
	var in struct {
		MediaType string          `json:"mediaType"`
		MediaID   int64           `json:"mediaId"`
		Seasons   json.RawMessage `json:"seasons"` // numbers, or "all"
		Is4K      bool            `json:"is4k"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&in); err != nil || in.MediaID <= 0 ||
		(in.MediaType != "movie" && in.MediaType != "tv") {
		refuse(w, http.StatusBadRequest, "That is not a request for a film or show")
		return
	}
	kind := holyKind(in.MediaType)
	ask := obj{"kind": kind, "id": "tmdb:" + strconv.FormatInt(in.MediaID, 10)}
	if in.Is4K {
		ask["four_k"] = true
	}
	if raw := strings.TrimSpace(string(in.Seasons)); kind == "show" && raw != "" && raw != "null" && raw != `"all"` {
		var nums []int
		if err := json.Unmarshal(in.Seasons, &nums); err != nil {
			refuse(w, http.StatusBadRequest, "The seasons must be numbers")
			return
		}
		// HolyArrs takes an empty list for the whole show, which nobody
		// asked for here.
		if len(nums) == 0 {
			refuse(w, http.StatusAccepted, "No seasons available to request")
			return
		}
		ask["seasons"] = nums
	}
	var made struct {
		Ask haAsk `json:"ask"`
	}
	if err := s.ha.call(r.Context(), token, http.MethodPost, "/asks", ask, &made); err != nil {
		if statusOf(err) == http.StatusTooManyRequests {
			refuse(w, http.StatusForbidden, "Request quota exceeded") // Seerr's words, which Moonfin looks for
			return
		}
		fail(w, err)
		return
	}
	own, err := s.owned(r.Context(), token)
	if err != nil {
		own = owned{} // the request is made; only its library state is missing
	}
	answer(w, http.StatusCreated, request(made.Ask, own, nil))
}

func (s *server) cancelRequest(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	if err := s.ha.call(r.Context(), token, http.MethodDelete, "/asks/"+id, nil, nil); err != nil {
		fail(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *server) decide(what string) func(http.ResponseWriter, *http.Request, string) {
	return func(w http.ResponseWriter, r *http.Request, token string) {
		id, ok := idOf(w, r)
		if !ok {
			return
		}
		var got struct {
			Ask haAsk `json:"ask"`
		}
		if err := s.ha.call(r.Context(), token, http.MethodPost, "/asks/"+id+"/"+what, struct{}{}, &got); err != nil {
			fail(w, err)
			return
		}
		own, err := s.owned(r.Context(), token)
		if err != nil {
			own = owned{}
		}
		answer(w, http.StatusOK, request(got.Ask, own, nil))
	}
}

func (s *server) quota(w http.ResponseWriter, r *http.Request, token string) {
	id, ok := idOf(w, r)
	if !ok {
		return
	}
	me, err := s.whoIs(r.Context(), token)
	if err != nil {
		fail(w, err)
		return
	}
	if strconv.FormatInt(me.ID, 10) != id {
		refuse(w, http.StatusForbidden, "You can only see your own limit")
		return
	}
	var l struct {
		NoLimit bool        `json:"no_limit"`
		Movies  haKindLimit `json:"movies"`
		Shows   haKindLimit `json:"shows"`
	}
	if err := s.get(r.Context(), token, "/asks/limit", &l); err != nil {
		fail(w, err)
		return
	}
	answer(w, http.StatusOK, obj{"movie": quota(l.Movies, l.NoLimit), "tv": quota(l.Shows, l.NoLimit)})
}
