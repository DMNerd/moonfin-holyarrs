package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

// fake is a stand-in HolyArrs: canned answers by "METHOD /path", and a
// record of what it was asked.
type fake struct {
	mu      sync.Mutex
	answers map[string]string
	codes   map[string]int
	calls   []call
}

type call struct{ key, query, body, auth, cookie, csrf, apiKey string }

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b, _ := io.ReadAll(r.Body)
	key := r.Method + " " + strings.TrimPrefix(r.URL.Path, "/api/v1")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call{key, r.URL.RawQuery, string(b), r.Header.Get("Authorization"), r.Header.Get("Cookie"), r.Header.Get("X-CSRF-Token"), r.Header.Get("X-Api-Key")})
	if key == "POST /auth/login" || key == "POST /auth/media-server/jellyfin" {
		http.SetCookie(w, &http.Cookie{Name: "holyarrs_session_6262", Value: "sess"})
	}
	a, ok := f.answers[key]
	if code := f.codes[key]; code != 0 {
		w.WriteHeader(code)
	} else if !ok {
		w.WriteHeader(http.StatusNotFound)
	}
	_, _ = io.WriteString(w, a)
}

func (f *fake) last(t *testing.T, key string) call {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if f.calls[i].key == key {
			return f.calls[i]
		}
	}
	t.Fatalf("HolyArrs was never asked %s; got %v", key, f.calls)
	return call{}
}

const (
	testToken = "hak_test"
	testKey   = "hak_key"
	testUser  = "0123456789abcdef0123456789abcdef"
)

func setUp(t *testing.T, answers map[string]string) (*fake, http.Handler) {
	t.Helper()
	f := &fake{answers: map[string]string{
		"GET /auth/me":      `{"id":1,"name":"ada","csrf":"c5","perms":["ask","approve","auto_approve","auto_approve_shows","settings"]}`,
		"GET /titles/owned": `{"items":[{"kind":"movie","tmdb":"603","state":"owned"},{"kind":"show","tmdb":"1399","state":"partial"},{"kind":"movie","tmdb":"5","state":"downloading"}]}`,
		"GET /asks":         `{"asks":[]}`,
	}, codes: map[string]int{}}
	for k, v := range answers {
		f.answers[k] = v
	}
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	return f, newServer(newHolyArrs(srv.URL), "Moonfin", testUser)
}

func ask(t *testing.T, h http.Handler, method, path, body string, want int) obj {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	r.AddCookie(&http.Cookie{Name: sessionCookie, Value: testToken})
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	out := obj{}
	if s := strings.TrimSpace(w.Body.String()); strings.HasPrefix(s, "{") {
		if err := json.Unmarshal([]byte(s), &out); err != nil {
			t.Fatal(err)
		}
	}
	return out
}

// at walks into JSON: at(o, "media", "status") or at(o, "results", 0).
func at(t *testing.T, v any, path ...any) any {
	t.Helper()
	for _, p := range path {
		switch p := p.(type) {
		case string:
			v = v.(map[string]any)[p]
		case int:
			l, _ := v.([]any)
			if p >= len(l) {
				t.Fatalf("no item %d in %v", p, v)
			}
			v = l[p]
		}
	}
	return v
}

func same(t *testing.T, what string, got, want any) {
	t.Helper()
	g, _ := json.Marshal(got)
	w, _ := json.Marshal(want)
	if string(g) != string(w) {
		t.Errorf("%s = %s, want %s", what, g, w)
	}
}

func TestSignIn(t *testing.T) {
	for path, to := range map[string]string{"/auth/jellyfin": "POST /auth/media-server/jellyfin", "/auth/local": "POST /auth/login"} {
		f, h := setUp(t, map[string]string{to: `{"id":1}`, "POST /auth/app-tokens": `{"token":"hak_new"}`, "POST /auth/logout": `{}`})
		body := `{"username":"ada","password":"pw"}`
		if path == "/auth/local" {
			body = `{"email":"ada","password":"pw"}`
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1"+path, strings.NewReader(body)))
		if w.Code != 200 {
			t.Fatalf("%s = %d %s", path, w.Code, w.Body)
		}
		if c := w.Result().Cookies(); len(c) != 1 || c[0].Name != "connect.sid" || c[0].Value != "hak_new" {
			t.Errorf("%s cookies = %v", path, c)
		}
		if strings.Contains(w.Body.String(), "hak_") {
			t.Error("the sign-in is in the answer's body")
		}
		same(t, "sent", f.last(t, to).body, `{"name":"ada","password":"pw"}`)
		made := f.last(t, "POST /auth/app-tokens")
		same(t, "cookie", made.cookie, "holyarrs_session_6262=sess")
		same(t, "csrf", made.csrf, "c5")
		f.last(t, "POST /auth/logout") // the browser session does not linger
	}
}

func TestSignInRefused(t *testing.T) {
	try := func(h http.Handler) (int, string, int) {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest("POST", "/api/v1/auth/jellyfin", strings.NewReader(`{"username":"a","password":"b"}`)))
		return w.Code, w.Body.String(), len(w.Result().Cookies())
	}
	f, h := setUp(t, map[string]string{"POST /auth/media-server/jellyfin": `{"error":"wrong name or password"}`})
	f.codes["POST /auth/media-server/jellyfin"] = 401
	if code, body, n := try(h); code != 401 || n != 0 || !strings.Contains(body, "wrong name") {
		t.Errorf("wrong password = %d %s", code, body)
	}
	// Someone with a HolyArrs password gets no app sign-in through Jellyfin.
	f, h = setUp(t, map[string]string{"POST /auth/media-server/jellyfin": `{"id":1}`, "POST /auth/app-tokens": `{"code":"reauth"}`, "POST /auth/logout": ``})
	f.codes["POST /auth/app-tokens"] = 403
	if code, body, n := try(h); code != 403 || n != 0 || !strings.Contains(body, "Local") {
		t.Errorf("person with a password = %d %s", code, body)
	}
	f.last(t, "POST /auth/logout")
	_, h = setUp(t, map[string]string{"POST /auth/media-server/jellyfin": `{"two_factor":true,"ticket":"x"}`})
	if code, _, n := try(h); code != 403 || n != 0 {
		t.Errorf("two-factor = %d", code)
	}
}

func TestNeedsSession(t *testing.T) {
	f, h := setUp(t, nil)
	for _, cookie := range []string{"", "s:guess", "hak_" + strings.Repeat("x", 300)} {
		for _, p := range []string{"GET /auth/me", "GET /request", "POST /request", "GET /movie/603", "GET /service/radarr", "DELETE /request/1"} {
			m, path, _ := strings.Cut(p, " ")
			r := httptest.NewRequest(m, "/api/v1"+path, nil)
			if cookie != "" {
				r.AddCookie(&http.Cookie{Name: sessionCookie, Value: cookie})
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != 403 {
				t.Errorf("%s with cookie %.10q = %d", p, cookie, w.Code)
			}
		}
	}
	if len(f.calls) != 0 {
		t.Errorf("HolyArrs was asked %v", f.calls)
	}
	// An ended sign-in must read as one, so Moonbase forgets it.
	f.codes["GET /auth/me"] = 401
	ask(t, h, "GET", "/auth/me", "", 403)
}

func TestMe(t *testing.T) {
	f, h := setUp(t, nil)
	me := ask(t, h, "GET", "/auth/me", "", 200)
	same(t, "id", me["id"], 1)
	same(t, "permissions", me["permissions"], permRequest|permManageRequests|permRequestView|permAutoApprove)
	same(t, "authorization", f.last(t, "GET /auth/me").auth, "Bearer "+testToken)
}

const items = `{"items":[
 {"tmdb_id":"603","kind":"movie","name":"The Matrix","year":1999,"poster":"https://image.tmdb.org/t/p/w500/p.jpg","genres":["Action","Science Fiction"]},
 {"tmdb_id":"1399","kind":"show","name":"Thrones","year":2011,"genres":["Sci-Fi & Fantasy"]},
 {"tmdb_id":"7","kind":"movie","name":"Asked","genres":[],"ask":{"state":"asked"}},
 {"tmdb_id":"8","kind":"movie","name":"New","genres":null}],"next":3}`

func TestLists(t *testing.T) {
	f, h := setUp(t, map[string]string{"GET /discover": items, "GET /explore/catalog": items})
	p := ask(t, h, "GET", "/discover/trending?page=1", "", 200)
	film, show := at(t, p, "results", 0), at(t, p, "results", 1)
	same(t, "poster", at(t, film, "posterPath"), "/p.jpg")
	same(t, "genres", at(t, film, "genreIds"), []int{28, 878})
	same(t, "title", at(t, film, "title"), "The Matrix")
	same(t, "date", at(t, film, "releaseDate"), "1999")
	same(t, "film status", at(t, film, "mediaInfo", "status"), mediaAvailable)
	same(t, "show type", at(t, show, "mediaType"), "tv")
	same(t, "show name", at(t, show, "name"), "Thrones")
	same(t, "show status", at(t, show, "mediaInfo", "status"), mediaPartial)
	same(t, "asked status", at(t, p, "results", 2, "mediaInfo", "status"), mediaPending)
	same(t, "new title", at(t, p, "results", 3, "mediaInfo"), nil)
	same(t, "one page", p["totalPages"], 1)
	same(t, "page 2", len(at(t, ask(t, h, "GET", "/discover/trending?page=2", "", 200), "results").([]any)), 0)

	p = ask(t, h, "GET", "/discover/movies?page=2&genre=28,878&sortBy=vote_average.desc&voteAverageGte=7.3&primaryReleaseDateGte=2020-01-01", "", 200)
	same(t, "pages", p["totalPages"], 3)
	same(t, "query", f.last(t, "GET /explore/catalog").query, "from=2020-01-01&min=7&page=2&sort=score&type=movies&with=28%2C878")
	n := len(f.calls)
	same(t, "unknown filter", len(at(t, ask(t, h, "GET", "/discover/tv?network=213", "", 200), "results").([]any)), 0)
	same(t, "not asked", len(f.calls), n)
}

func TestSearch(t *testing.T) {
	answers := map[string]string{
		"GET /titles/lookup": `{"results":[{"name":"Dune: Part Two","ids":{"tmdb":"1"}},{"name":"No id","ids":{}}]}`,
		"GET /shows/lookup":  `[{"name":"Dune","ids":{"tmdb":"2"},"title_id":0}]`}
	f, h := setUp(t, answers)
	p := ask(t, h, "GET", "/search?query=dune&page=1", "", 200)
	same(t, "count", len(p["results"].([]any)), 2)
	same(t, "exact name first", at(t, p, "results", 0, "name"), "Dune")
	same(t, "film second", at(t, p, "results", 1, "title"), "Dune: Part Two")
	// Shows switched off: films still answer.
	f.codes["GET /shows/lookup"] = 409
	same(t, "films only", len(ask(t, h, "GET", "/search?query=dune", "", 200)["results"].([]any)), 1)
	f.codes["GET /titles/lookup"] = 409
	ask(t, h, "GET", "/search?query=dune", "", 409)
}

const showPage = `{"tmdb_id":"1399","kind":"show","name":"Thrones","year":2011,"title_id":4,"genres":["Drama"],"score":8.4,"status":"Ended","rating":"TV-MA",
 "people":[{"id":"9","name":"P","role":"actor","character":"C"},{"id":"10","name":"Q","role":"creator"}],
 "dates":{"first_air":"2011-04-17","last_air":"2019-05-19"},
 "seasons":[{"number":0,"episode_count":5},{"number":1,"episode_count":10},{"number":2,"episode_count":10}],
 "similar":[{"tmdb_id":"603","kind":"movie","name":"M"}]}`

func TestShowPage(t *testing.T) {
	_, h := setUp(t, map[string]string{
		"GET /metadata/show/1399": showPage,
		"GET /shows/lookup":       `[{"ids":{"tmdb":"1399","tvdb":"121361","imdb":"tt0944947"}}]`,
		"GET /titles/4/seasons":   `{"seasons":[{"number":1,"aired":10,"in_library":10},{"number":2,"aired":10,"in_library":3}]}`,
		"GET /asks": `{"asks":[{"id":3,"kind":"show","tmdb_id":"1399","seasons":[],"state":"approved","title_id":4,"asked_by":{"id":1,"name":"ada"},"asked_at":"2026-12-26T10:00:00Z",
		  "download":{"phase":"downloading","size":100,"size_left":40,"eta":90061}},{"id":4,"kind":"show","tmdb_id":"5","state":"asked"}]}`,
	})
	d := ask(t, h, "GET", "/tv/1399", "", 200)
	same(t, "seasons", d["numberOfSeasons"], 2)
	same(t, "date", d["firstAirDate"], "2011-04-17")
	same(t, "tvdb", at(t, d, "externalIds", "tvdbId"), 121361)
	same(t, "cast", at(t, d, "credits", "cast", 0, "character"), "C")
	same(t, "crew", at(t, d, "credits", "crew", 0, "department"), "Writing")
	same(t, "season 1", at(t, d, "mediaInfo", "seasons", 0, "status"), mediaAvailable)
	same(t, "season 2", at(t, d, "mediaInfo", "seasons", 1, "status"), mediaPartial)
	same(t, "only its own request", len(at(t, d, "mediaInfo", "requests").([]any)), 1)
	// A whole-show ask covers every season, or Moonfin would offer them again.
	same(t, "asked seasons", at(t, d, "mediaInfo", "requests", 0, "seasonCount"), 2)
	same(t, "download", at(t, d, "mediaInfo", "downloadStatus", 0),
		obj{"downloadId": "holyarrs-3", "status": "downloading", "size": 100, "sizeLeft": 40, "timeLeft": "1.01:01:01"})
	same(t, "similar", at(t, ask(t, h, "GET", "/tv/1399/recommendations", "", 200), "results", 0, "id"), 603)
	ask(t, h, "GET", "/tv/..%2Fasks", "", 404)
	ask(t, h, "GET", "/tv/01", "", 404)
}

func TestFilmPageAndCollection(t *testing.T) {
	_, h := setUp(t, map[string]string{"GET /metadata/movie/603": `{"tmdb_id":"603","kind":"movie","name":"The Matrix","runtime_minutes":136,"rating":"R",
	 "dates":{"theaters":"1999-03-31","physical":"1999-09-21"},"collection":{"id":"2344","name":"Matrix","parts":[{"tmdb_id":"603","kind":"movie","name":"The Matrix"},{"tmdb_id":"604","kind":"movie","name":"Reloaded"}]}}`})
	ask(t, h, "GET", "/collection/2344", "", 404)
	d := ask(t, h, "GET", "/movie/603", "", 200)
	same(t, "runtime", d["runtime"], 136)
	same(t, "date", d["releaseDate"], "1999-03-31")
	same(t, "rating", at(t, d, "releases", "results", 0, "release_dates", 0, "certification"), "R")
	same(t, "collection", at(t, d, "collection", "id"), 2344)
	c := ask(t, h, "GET", "/collection/2344", "", 200)
	same(t, "owned part", at(t, c, "parts", 0, "mediaInfo", "status"), mediaAvailable)
	same(t, "missing part", at(t, c, "parts", 1, "mediaInfo"), nil)
}

func TestMakeRequest(t *testing.T) {
	f, h := setUp(t, map[string]string{"POST /asks": `{"ask":{"id":12,"kind":"show","tmdb_id":"5","seasons":[2],"state":"asked","asked_by":{"id":1,"name":"ada"},"asked_at":"2026-12-26T10:00:00Z"}}`})
	for in, want := range map[string]string{
		`{"mediaType":"movie","mediaId":603}`:                           `{"id":"tmdb:603","kind":"movie"}`,
		`{"mediaType":"movie","mediaId":603,"is4k":true}`:               `{"four_k":true,"id":"tmdb:603","kind":"movie"}`,
		`{"mediaType":"tv","mediaId":5,"seasons":"all","profileId":3}`:  `{"id":"tmdb:5","kind":"show"}`,
		`{"mediaType":"tv","mediaId":5,"seasons":[2,3],"tvdbId":77}`:    `{"id":"tmdb:5","kind":"show","seasons":[2,3]}`,
		`{"mediaType":"movie","mediaId":603,"seasons":[],"is4k":false}`: `{"id":"tmdb:603","kind":"movie"}`,
	} {
		o := ask(t, h, "POST", "/request", in, 201)
		same(t, "request id", o["id"], 12)
		same(t, "sent for "+in, f.last(t, "POST /asks").body, want)
	}
	n := len(f.calls)
	ask(t, h, "POST", "/request", `{"mediaType":"tv","mediaId":5,"seasons":[]}`, 202)
	ask(t, h, "POST", "/request", `{"mediaType":"tv","mediaId":5,"seasons":["x"]}`, 400)
	ask(t, h, "POST", "/request", `{"mediaType":"artist","mediaId":5}`, 400)
	ask(t, h, "POST", "/request", `{"mediaType":"movie"}`, 400)
	same(t, "nothing sent", len(f.calls), n)

	f.answers["POST /asks"] = `{"error":"already in the Library"}`
	f.codes["POST /asks"] = 409
	same(t, "reason", ask(t, h, "POST", "/request", `{"mediaType":"movie","mediaId":603}`, 409)["message"], "already in the Library")
	f.codes["POST /asks"] = 429
	if m := ask(t, h, "POST", "/request", `{"mediaType":"movie","mediaId":603}`, 403)["message"].(string); !strings.Contains(strings.ToLower(m), "quota") {
		t.Errorf("limit message = %q", m)
	}
}

func TestRequests(t *testing.T) {
	f, h := setUp(t, map[string]string{"GET /asks": `{"asks":[
	 {"id":1,"kind":"movie","tmdb_id":"603","name":"The Matrix","state":"available","title_id":1,"asked_by":{"id":1,"name":"ada"},"asked_at":"2026-12-01T10:00:00Z"},
	 {"id":2,"kind":"movie","tmdb_id":"5","name":"Five","state":"approved","title_id":2,"asked_by":{"id":2,"name":"bo"},"asked_at":"2026-12-03T10:00:00Z"},
	 {"id":3,"kind":"show","tmdb_id":"70","name":"S","state":"asked","seasons":[1],"asked_by":{"id":2,"name":"bo"},"asked_at":"2026-12-02T10:00:00Z"},
	 {"id":4,"kind":"movie","tmdb_id":"71","name":"T","state":"turned_down","asked_by":{"id":2,"name":"bo"},"asked_at":"2026-11-02T10:00:00Z"},
	 {"id":5,"kind":"movie","tmdb_id":"72","name":"F","state":"approved","title_id":null,"asked_by":{"id":2,"name":"bo"},"asked_at":"2026-11-01T10:00:00Z"},
	 {"id":6,"kind":"artist","tmdb_id":"","name":"Band","state":"asked"}]}`,
		"POST /asks/3/approve": `{"ask":{"id":3,"kind":"show","tmdb_id":"70","state":"approved","title_id":9}}`, "POST /asks/3/turn-down": `{"ask":{"id":3,"state":"turned_down"}}`, "DELETE /asks/3": ``})
	ids := func(q string) string {
		out := []string{}
		for _, r := range ask(t, h, "GET", "/request?"+q, "", 200)["results"].([]any) {
			b, _ := json.Marshal(r.(map[string]any)["id"])
			out = append(out, string(b))
		}
		return strings.Join(out, ",")
	}
	for q, want := range map[string]string{
		"filter=all&take=20": "2,3,1,4,5", "take=2&skip=1": "3,1", "take=20&skip=99": "", "filter=pending": "3", "filter=processing": "2",
		"filter=available": "1", "filter=failed": "5", "requestedBy=1": "1", "mediaType=tv": "3",
	} {
		same(t, q, ids(q), want)
	}
	p := ask(t, h, "GET", "/request?take=2", "", 200)
	same(t, "page info", p["pageInfo"], obj{"page": 1, "pages": 3, "pageSize": 2, "results": 5})
	same(t, "status", at(t, p, "results", 0, "media", "status"), mediaProcessing)
	same(t, "asker", at(t, p, "results", 0, "requestedBy", "displayName"), "bo")
	n := ask(t, h, "GET", "/request/count", "", 200)
	same(t, "counts", []any{n["total"], n["pending"], n["tv"], n["declined"]}, []int{5, 1, 1, 1})

	same(t, "approve", ask(t, h, "POST", "/request/3/approve", "", 200)["status"], requestApproved)
	same(t, "decline", ask(t, h, "POST", "/request/3/decline", "", 200)["status"], requestDeclined)
	ask(t, h, "DELETE", "/request/3", "", 204)
	f.last(t, "DELETE /asks/3")
	ask(t, h, "DELETE", "/request/99", "", 404)
}

func TestQuota(t *testing.T) {
	_, h := setUp(t, map[string]string{"GET /asks/limit": `{"movies":{"per_week":5,"used":5,"left":0},"shows":{"no_limit":true}}`})
	q := ask(t, h, "GET", "/user/1/quota", "", 200)
	same(t, "movie", q["movie"], obj{"days": 7, "limit": 5, "used": 5, "remaining": 0, "restricted": true})
	same(t, "tv", q["tv"], obj{"used": 0, "restricted": false})
	ask(t, h, "GET", "/user/2/quota", "", 403)
}

func TestHolyArrsDown(t *testing.T) {
	var logs strings.Builder
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	h := newServer(newHolyArrs("http://127.0.0.1:1"), "Moonfin", "")
	ask(t, h, "GET", "/search?query=secretfilm", "", 502)
	if s := logs.String(); !strings.Contains(s, "did not answer") || strings.Contains(s, "secretfilm") || strings.Contains(s, testToken) {
		t.Errorf("log = %s", s)
	}
	ask(t, h, "GET", "/discover/trending", "", 502)
	ask(t, h, "GET", "/status", "", 200)
	ask(t, h, "GET", "/no/such/thing", "", 404)
}

// askKey asks the way Jellyfin Enhanced does.
func askKey(t *testing.T, h http.Handler, key, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	r.Header.Set("X-Api-Key", key)
	r.Header.Set("X-Api-User", "1")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("%s %s = %d %s, want %d", method, path, w.Code, w.Body, want)
	}
	return w
}

func TestAPIKey(t *testing.T) {
	f, h := setUp(t, map[string]string{"POST /asks": `{"ask":{"id":4,"kind":"show","tmdb_id":"1399","state":"asked","asked_by":{"id":1}}}`})
	var got obj
	if err := json.Unmarshal(askKey(t, h, testKey, "GET", "/user?take=1000", "", 200).Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	same(t, "people", at(t, got, "pageInfo", "results"), 1)
	same(t, "id", at(t, got, "results", 0, "id"), 1)
	same(t, "Jellyfin user", at(t, got, "results", 0, "jellyfinUserId"), testUser)
	c := f.last(t, "GET /auth/me")
	same(t, "key", c.auth, "Bearer "+testKey)
	same(t, "API key", c.apiKey, "") // a full key must not get through

	askKey(t, h, testKey, "POST", "/request", `{"mediaType":"tv","mediaId":1399,"seasons":[2]}`, 201)
	same(t, "key", f.last(t, "POST /asks").auth, "Bearer "+testKey)
}

func TestAPIKeyRefused(t *testing.T) {
	f, h := setUp(t, nil)
	for _, k := range []string{"", "MTY3NDg1", "key:hak_x", "hak_" + strings.Repeat("x", 300)} {
		askKey(t, h, k, "GET", "/user", "", 403)
		askKey(t, h, k, "POST", "/request", `{"mediaType":"movie","mediaId":603}`, 403)
	}
	if len(f.calls) != 0 {
		t.Errorf("HolyArrs was asked %v", f.calls)
	}
	f.codes["GET /auth/me"] = 401
	askKey(t, h, testKey, "GET", "/user", "", 401)
}

func TestSeasonAndLists(t *testing.T) {
	f, h := setUp(t, map[string]string{"GET /metadata/show/1399/seasons/1": `{"tmdb_id":"1399","season":1,"episodes":[{"number":1,"name":"Winter Is Coming","air_day":"2011-04-17","still":"https://image.tmdb.org/t/p/w300/s.jpg"}]}`})
	s := ask(t, h, "GET", "/tv/1399/season/1", "", 200)
	same(t, "name", s["name"], "Season 1")
	same(t, "date", at(t, s, "episodes", 0, "airDate"), "2011-04-17")
	same(t, "number", at(t, s, "episodes", 0, "episodeNumber"), 1)
	for _, p := range []string{"/tv/1399/season/x", "/tv/1399/season/-1", "/tv/x/season/1"} {
		n := len(f.calls)
		ask(t, h, "GET", p, "", 404)
		same(t, "calls", len(f.calls), n)
	}
	same(t, "seasons by themselves", ask(t, h, "GET", "/settings/main", "", 200)["partialRequestsEnabled"], true)
	if b := askKey(t, h, testKey, "GET", "/genres/movie", "", 200).Body.String(); !strings.Contains(b, `"name":"Western"`) {
		t.Errorf("genres = %s", b)
	}
}

func TestMakeKey(t *testing.T) {
	f, _ := setUp(t, map[string]string{"POST /auth/login": `{"id":1}`, "POST /auth/app-tokens": `{"token":"hak_new"}`, "POST /auth/logout": `{}`})
	srv := httptest.NewServer(f)
	defer srv.Close()
	var out strings.Builder
	if err := makeKey(strings.NewReader("ada\n p w \n"), &out, newHolyArrs(srv.URL)); err != nil {
		t.Fatal(err)
	}
	same(t, "out", out.String(), "hak_new\n")
	same(t, "sent", f.last(t, "POST /auth/login").body, `{"name":"ada","password":" p w "}`)
	same(t, "device", f.last(t, "POST /auth/app-tokens").body, `{"device":"Jellyfin Enhanced"}`)
	out.Reset()
	if err := makeKey(strings.NewReader("ada\n"), &out, newHolyArrs(srv.URL)); err == nil || out.Len() != 0 {
		t.Errorf("no password = %v %q", err, out.String())
	}
}

func TestSearchRating(t *testing.T) {
	_, h := setUp(t, map[string]string{"GET /titles/lookup": `[{"name":"Heat","ids":{"tmdb":"949"},"score":7.9,"votes":12},{"name":"Heat 2","ids":{"tmdb":"9"}}]`, "GET /shows/lookup": `[]`})
	got := ask(t, h, "GET", "/search?query=heat", "", 200)
	same(t, "rating", at(t, got, "results", 0, "voteAverage"), 7.9)
	same(t, "no rating", at(t, got, "results", 1, "voteAverage"), nil)
}
