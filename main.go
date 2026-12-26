// moonfin-holyarrs lets Moonfin request films and shows from HolyArrs.
//
// Moonfin's server plugin, Moonbase, only knows how to talk to Seerr. This
// program answers the part of Seerr's API that Moonfin uses and passes
// everything on to HolyArrs. It keeps no data and no passwords of its own.
package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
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

	srv := &http.Server{
		Addr:              addr,
		Handler:           newServer(newHolyArrs(base), env("DEVICE_NAME", "Moonfin")),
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
