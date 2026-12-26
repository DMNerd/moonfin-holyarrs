// moonfin-holyarrs lets Moonfin request films and shows from HolyArrs.
//
// Moonfin's server plugin, Moonbase, only knows how to talk to Seerr, and so
// does the Jellyfin Enhanced plugin. This program answers the part of Seerr's
// API that they use and passes everything on to HolyArrs. It keeps no data
// and no passwords of its own.
package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"
)

func main() {
	base := env("HOLYARRS_URL", "http://holyarrs:6262")
	if u, err := url.Parse(base); err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		log.Fatalf("HOLYARRS_URL must be a full address such as http://holyarrs:6262, not %q", base)
	}
	addr := env("LISTEN", ":5055")

	// "check" is the container's health test: the image has no curl.
	if len(os.Args) > 1 && os.Args[1] == "check" {
		c := http.Client{Timeout: 3 * time.Second}
		res, err := c.Get("http://127.0.0.1" + addr[lastColon(addr):] + "/api/v1/status")
		if err != nil || res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	if len(os.Args) > 1 && os.Args[1] == "key" {
		if err := makeKey(os.Stdin, os.Stdout, newHolyArrs(base)); err != nil {
			log.SetFlags(0)
			log.Fatal(err)
		}
		return
	}

	// Jellyfin writes its user IDs with and without dashes; Seerr without.
	jellyfinUser := strings.ToLower(strings.ReplaceAll(env("JELLYFIN_USER_ID", ""), "-", ""))
	if b, err := hex.DecodeString(jellyfinUser); jellyfinUser != "" && (err != nil || len(b) != 16) {
		log.Fatal("JELLYFIN_USER_ID must be the 32 letters and digits after userId= in the address of that person's page in Jellyfin's dashboard")
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           newServer(newHolyArrs(base), env("DEVICE_NAME", "Moonfin"), jellyfinUser),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		end, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(end)
	}()
	log.Printf("listening on %s, HolyArrs at %s", addr, base)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}

// makeKey signs in with the name and password on the first two lines of in,
// and writes a key for Jellyfin Enhanced: an app sign-in like Moonfin's.
func makeKey(in io.Reader, out io.Writer, ha *holyArrs) error {
	lines := bufio.NewScanner(in)
	lines.Scan()
	name := strings.TrimSpace(lines.Text())
	lines.Scan()
	password := lines.Text()
	if name == "" || password == "" {
		return errors.New("send your HolyArrs name and password as two lines")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	key, _, err := ha.signIn(ctx, "/auth/login", name, password, "Jellyfin Enhanced")
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(out, key)
	return err
}

func env(name, fallback string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return fallback
}

func lastColon(s string) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] == ':' {
			return i
		}
	}
	return 0
}
