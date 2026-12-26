# moonfin-holyarrs

Request films and shows from [HolyArrs](https://github.com/HolyArrs/HolyArrs) inside [Moonfin](https://github.com/Moonfin-Client).

Moonfin's server plugin, Moonbase, only knows how to talk to Seerr. This small program answers the part of Seerr's API that Moonfin uses, and passes everything on to HolyArrs. Seerr itself isn't needed.

```
Moonfin (TV, phone, web) → Moonbase (Jellyfin plugin) → moonfin-holyarrs → HolyArrs
```

This is an unofficial project, not made or supported by HolyArrs, Moonfin or Seerr. It was tested with HolyArrs 1.4.15 and written against Moonbase 3.2.0.

## What works

- Trending, popular and upcoming titles, browsing by genre, and search
- Film and show pages with cast, trailers, similar titles and collections
- What you already have, what is requested, and how far a download is
- Requesting a film or chosen seasons, and cancelling a request
- Approving and declining, for people who may approve in HolyArrs

## What doesn't

- Problem reports, watchlists, and the calendar rows
- "Get a different release" for stuck downloads
- Browsing by studio, network or keyword (these lists stay empty)
- A collection opens only after one of its films has been opened
- Signing in with Quick Connect, or to a HolyArrs account with two-factor sign-in

## Setup

1. Run the container where both Jellyfin and HolyArrs can be reached:

   ```sh
   podman build -t moonfin-holyarrs .
   podman run -d --name moonfin-holyarrs --network <your network> \
     -e HOLYARRS_URL=http://holyarrs:6262 moonfin-holyarrs
   ```

   Don't publish its port to the internet. Only Jellyfin needs to reach it.

2. Add the name used in `HOLYARRS_URL` to HolyArrs' `HOLYARRS_ALLOWED_HOSTS`.
3. In Jellyfin, open **Dashboard > Plugins > Moonbase > Integrations**. Turn **Seerr** on and set its URL to `http://moonfin-holyarrs:5055`.
4. In Moonfin, open **Settings > Integrations > Seerr** and sign in:
   - **Local**, if you have a HolyArrs password: your HolyArrs name and password.
   - **Jellyfin**, if you don't: your Jellyfin account. The owner has to allow Jellyfin sign-in in HolyArrs.

| Variable | What it is | Default |
|---|---|---|
| `HOLYARRS_URL` | Where HolyArrs answers | `http://holyarrs:6262` |
| `LISTEN` | Address to listen on | `:5055` |
| `DEVICE_NAME` | Name of the sign-in in HolyArrs' My account | `Moonfin` |

## Passwords and sign-ins

The program stores nothing. It uses your password once, to get an app sign-in from HolyArrs, and hands that to Moonbase as its session cookie. Moonbase keeps it on the Jellyfin server.

An app sign-in can't reach HolyArrs' settings or people. It ends after 90 days without use, when you change your HolyArrs password, or when you remove it in HolyArrs under **My account**. HolyArrs allows 20 per person, and every sign-in from Moonfin makes a new one.

## Development

```sh
go test -race ./...
```

There are no dependencies outside Go's standard library.
