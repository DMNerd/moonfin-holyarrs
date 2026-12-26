package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// The parts of HolyArrs' answers this program reads.
type (
	haMe struct {
		ID    int64    `json:"id"`
		Name  string   `json:"name"`
		Via   string   `json:"via"`
		CSRF  string   `json:"csrf"`
		Perms []string `json:"perms"`
	}
	haWho struct {
		ID          int64  `json:"id"`
		Name        string `json:"name"`
		DisplayName string `json:"display_name"`
	}
	haDownload struct {
		Phase    string `json:"phase"`
		Size     int64  `json:"size"`
		SizeLeft *int64 `json:"size_left"`
		ETA      *int64 `json:"eta"`
	}
	haAsk struct {
		ID          int64       `json:"id"`
		Kind        string      `json:"kind"`
		TMDBID      string      `json:"tmdb_id"`
		Seasons     []int       `json:"seasons"`
		FourK       bool        `json:"four_k"`
		Name        string      `json:"name"`
		Year        *int        `json:"year"`
		Poster      string      `json:"poster"`
		State       string      `json:"state"` // asked, approved, turned_down, available
		TitleID     *int64      `json:"title_id"`
		AskedBy     haWho       `json:"asked_by"`
		AskedAt     time.Time   `json:"asked_at"`
		DecidedBy   *haWho      `json:"decided_by"`
		DecidedAt   *time.Time  `json:"decided_at"`
		AvailableAt *time.Time  `json:"available_at"`
		Download    *haDownload `json:"download"`
		Problem     string      `json:"problem"`
		Adding      bool        `json:"adding"`
	}
	haAskBrief struct {
		State string `json:"state"`
	}
	haItem struct {
		TMDBID    string      `json:"tmdb_id"`
		Kind      string      `json:"kind"`
		Name      string      `json:"name"`
		Year      int         `json:"year"`
		Poster    string      `json:"poster"`
		Backdrop  string      `json:"backdrop"`
		Overview  string      `json:"overview"`
		Genres    []string    `json:"genres"`
		Lang      string      `json:"lang"`
		InLibrary bool        `json:"in_library"`
		TitleID   int64       `json:"title_id"`
		OwnedOn   []string    `json:"owned_on"`
		Ask       *haAskBrief `json:"ask"`
		Score     float64     `json:"score"`
		Votes     int         `json:"votes"`
	}
	haDetails struct {
		haItem
		RuntimeMinutes int     `json:"runtime_minutes"`
		EpisodeRuntime int     `json:"episode_runtime"`
		Rating         string  `json:"rating"`
		Score          float64 `json:"score"`
		Votes          int     `json:"votes"`
		People         []struct {
			ID        string `json:"id"`
			Name      string `json:"name"`
			Role      string `json:"role"`
			Character string `json:"character"`
			Profile   string `json:"profile"`
		} `json:"people"`
		Status        string `json:"status"`
		Tagline       string `json:"tagline"`
		OriginalTitle string `json:"original_title"`
		Budget        int64  `json:"budget"`
		Revenue       int64  `json:"revenue"`
		Dates         *struct {
			Theaters string `json:"theaters"`
			Digital  string `json:"digital"`
			Physical string `json:"physical"`
			FirstAir string `json:"first_air"`
			LastAir  string `json:"last_air"`
		} `json:"dates"`
		Seasons []struct {
			Number       int `json:"number"`
			EpisodeCount int `json:"episode_count"`
			Year         int `json:"year"`
		} `json:"seasons"`
		OriginalLanguage string   `json:"original_language"`
		Similar          []haItem `json:"similar"`
		Videos           []struct {
			Key  string `json:"key"`
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"videos"`
		Streaming []struct {
			ID   int64  `json:"id"`
			Name string `json:"name"`
			Logo string `json:"logo"`
		} `json:"streaming"`
		Collection *struct {
			ID    string   `json:"id"`
			Name  string   `json:"name"`
			Parts []haItem `json:"parts"`
		} `json:"collection"`
	}
	// haFound is a search hit; films and shows share these fields.
	haFound struct {
		Name             string            `json:"name"`
		Year             int               `json:"year"`
		Overview         string            `json:"overview"`
		OriginalLanguage string            `json:"original_language"`
		IDs              map[string]string `json:"ids"`
		Poster           string            `json:"poster"`
		Backdrop         string            `json:"backdrop"`
		Genres           []string          `json:"genres"`
		Score            float64           `json:"score"`
		Votes            int               `json:"votes"`
		TitleID          int64             `json:"title_id"`
		OwnedOn          []string          `json:"owned_on"`
		Ask              *haAskBrief       `json:"ask"`
		// Only in a person's films.
		Roles      []string `json:"roles"`
		Characters []string `json:"characters"`
		Popularity float64  `json:"popularity"`
	}
	haOwned struct {
		Kind  string `json:"kind"`
		TMDB  string `json:"tmdb"`
		State string `json:"state"` // owned, partial, downloading, requested, wanted
	}
	haSeason struct {
		Number      int `json:"number"`
		Aired       int `json:"aired"`
		InLibrary   int `json:"in_library"`
		Missing     int `json:"missing"`
		Downloading int `json:"downloading"`
		Kept        int `json:"kept"`
	}
	haSeasonPage struct {
		Episodes []struct {
			Number   int    `json:"number"`
			Name     string `json:"name"`
			Overview string `json:"overview"`
			Still    string `json:"still"`
			AirDay   string `json:"air_day"`
		} `json:"episodes"`
	}
	haKindLimit struct {
		PerWeek int  `json:"per_week"`
		Used    int  `json:"used"`
		Left    int  `json:"left"`
		NoLimit bool `json:"no_limit"`
	}
)

// haError is a refusal by HolyArrs, in its own words.
type haError struct {
	Status  int
	Message string
}

func (e *haError) Error() string { return fmt.Sprintf("HolyArrs answered %d: %s", e.Status, e.Message) }

func statusOf(err error) int {
	var e *haError
	if errors.As(err, &e) {
		return e.Status
	}
	return 0
}

const maxAnswer = 32 << 20

type holyArrs struct {
	base string
	c    *http.Client
}

func newHolyArrs(base string) *holyArrs {
	return &holyArrs{base: strings.TrimRight(base, "/"), c: &http.Client{
		Timeout: 25 * time.Second, // Moonbase gives up after 30
		// Following a redirect could send a password somewhere else.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

// call makes one request with a person's app sign-in.
func (h *holyArrs) call(ctx context.Context, token, method, path string, body, out any) error {
	// HolyArrs takes only app sign-ins this way. Its full API keys, which can
	// change every setting, are refused.
	_, err := h.do(ctx, method, path, http.Header{"Authorization": {"Bearer " + token}}, body, out)
	return err
}

func (h *holyArrs) do(ctx context.Context, method, path string, hdr http.Header, body, out any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, h.base+"/api/v1"+path, rd)
	if err != nil {
		return nil, err
	}
	for k, v := range hdr {
		req.Header[k] = v
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "moonfin-holyarrs")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := h.c.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	b, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer))
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		var e struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(b, &e)
		if e.Error == "" {
			e.Error = http.StatusText(res.StatusCode)
		}
		return res, &haError{res.StatusCode, e.Error}
	}
	if out != nil && len(b) > 0 {
		if err := json.Unmarshal(b, out); err != nil {
			return res, fmt.Errorf("HolyArrs' answer to %s was not understood: %w", method, err)
		}
	}
	return res, nil
}

var errTwoFactor = errors.New("this HolyArrs account uses two-factor sign-in, which can't be asked for here")

// signIn checks a name and password with HolyArrs and returns a lasting app
// sign-in for that person. The browser session needed to get it is ended
// again at once.
func (h *holyArrs) signIn(ctx context.Context, path, name, password, device string) (string, haMe, error) {
	var me haMe
	var first struct {
		TwoFactor bool `json:"two_factor"`
		Ticket    string
	}
	res, err := h.do(ctx, http.MethodPost, path, nil, map[string]string{"name": name, "password": password}, &first)
	if err != nil {
		return "", me, err
	}
	if first.Ticket != "" {
		return "", me, errTwoFactor
	}
	var cookies []string
	for _, c := range res.Cookies() {
		if c.Value != "" && c.MaxAge >= 0 {
			cookies = append(cookies, c.Name+"="+c.Value)
		}
	}
	if len(cookies) == 0 {
		return "", me, errors.New("HolyArrs accepted the password but gave no session")
	}
	hdr := http.Header{"Cookie": {strings.Join(cookies, "; ")}}
	if _, err := h.do(ctx, http.MethodGet, "/auth/me", hdr, nil, &me); err != nil {
		return "", me, err
	}
	hdr.Set("X-Csrf-Token", me.CSRF)
	var made struct {
		Token string `json:"token"`
	}
	_, err = h.do(ctx, http.MethodPost, "/auth/app-tokens", hdr, map[string]string{"device": device}, &made)
	// End the session even when the client has gone away.
	end, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = h.do(end, http.MethodPost, "/auth/logout", hdr, struct{}{}, nil)
	if err != nil {
		return "", me, err
	}
	if made.Token == "" {
		return "", me, errors.New("HolyArrs gave no app sign-in")
	}
	return made.Token, me, nil
}
