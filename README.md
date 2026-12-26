# moonfin-holyarrs

Request films and shows from [HolyArrs](https://github.com/HolyArrs/HolyArrs) inside [Moonfin](https://github.com/Moonfin-Client).

Moonfin's server plugin, Moonbase, only knows how to talk to Seerr. This small program answers the part of Seerr's API that Moonfin uses, and passes everything on to HolyArrs. Seerr itself isn't needed.

It can also serve the Seerr features of the [Jellyfin Enhanced](https://github.com/n00bcodr/Jellyfin-Enhanced) plugin, so you can request titles in Jellyfin's own web page. See [Jellyfin Enhanced](#jellyfin-enhanced).

```
Moonfin (TV, phone, web) → Moonbase (Jellyfin plugin) → moonfin-holyarrs → HolyArrs
```

This is an unofficial project, not made or supported by HolyArrs, Moonfin or Seerr. It runs with HolyArrs 1.4.15, Moonbase 3.2.0 on Jellyfin 12.4.0, and Moonfin 3.2.0 on a Samsung TV. Other Moonfin apps use the same plugin but haven't been tried.

## What works

- Trending, popular and upcoming titles, browsing by genre, and search
- Film and show pages with cast, trailers, similar titles and collections
- What you already have, what is requested, and how far a download is
- Requesting a film or chosen seasons, and cancelling a request
- Approving and declining, for people who may approve in HolyArrs

## What doesn't

- Problem reports, watchlists, and the calendar rows
- Notifications about requests
- "Get a different release" for stuck downloads
- Browsing by studio, network or keyword (these lists stay empty)
- A collection opens only after one of its films has been opened
- Signing in with Quick Connect, or to a HolyArrs account with two-factor sign-in

## Setup

You need HolyArrs, and Jellyfin with the [Moonbase plugin](https://github.com/Moonfin-Client/Plugin) installed. The easiest setup has all of them in containers on the same network.

### 1. Run the container

The image is `ghcr.io/dmnerd/moonfin-holyarrs`, for x86-64 and ARM64. The tag `1` follows every 1.x version; use a full version such as `1.0.0` to stay on one.

Run it one of these ways. Replace `media` with the network your Jellyfin and HolyArrs containers share (`podman network ls` lists them). With Docker, write `docker` where it says `podman`.

**Command line**

```sh
podman run -d --name moonfin-holyarrs --restart unless-stopped \
  --network media --read-only --cap-drop ALL \
  -e HOLYARRS_URL=http://holyarrs:6262 \
  ghcr.io/dmnerd/moonfin-holyarrs:1
```

**Compose**, next to the HolyArrs and Jellyfin services:

```yaml
services:
  moonfin-holyarrs:
    image: ghcr.io/dmnerd/moonfin-holyarrs:1
    container_name: moonfin-holyarrs
    restart: unless-stopped
    read_only: true
    cap_drop: [ALL]
    environment:
      HOLYARRS_URL: http://holyarrs:6262
    healthcheck:
      test: ["CMD", "/moonfin-holyarrs", "check"]
      interval: 5m
```

**Podman quadlet**, as `~/.config/containers/systemd/moonfin-holyarrs.container`:

```ini
[Unit]
Description=Lets Moonfin request titles from HolyArrs

[Container]
Image=ghcr.io/dmnerd/moonfin-holyarrs:1
AutoUpdate=registry
ContainerName=moonfin-holyarrs
Network=media
Environment=HOLYARRS_URL=http://holyarrs:6262
ReadOnly=true
DropCapability=ALL
NoNewPrivileges=true
HealthCmd=["/moonfin-holyarrs","check"]
HealthInterval=5m

[Service]
Restart=always

[Install]
WantedBy=default.target
```

Start it with `systemctl --user daemon-reload` and `systemctl --user start moonfin-holyarrs`.

Only Jellyfin has to reach the program, so don't publish its port. If Jellyfin runs somewhere else, open port 5055 to that machine alone, never to the internet.

| Variable | What it is | Default |
|---|---|---|
| `HOLYARRS_URL` | Where HolyArrs answers | `http://holyarrs:6262` |
| `LISTEN` | Address to listen on | `:5055` |
| `DEVICE_NAME` | Name of the sign-in in HolyArrs' My account | `Moonfin` |
| `JELLYFIN_USER_ID` | Only for Jellyfin Enhanced: whose key it uses | not set |

### 2. Let HolyArrs accept the name

HolyArrs only answers to host names it knows. Add the one from `HOLYARRS_URL` (here `holyarrs`) in HolyArrs' settings under **Allowed host names**, or in its environment, followed by a restart of HolyArrs:

```yaml
HOLYARRS_ALLOWED_HOSTS: holyarrs.example.com,holyarrs
```

This isn't needed when `HOLYARRS_URL` uses an IP address.

### 3. Turn it on in Moonbase

In Jellyfin, open **Dashboard > Plugins > Moonbase > Integrations > Seerr Integration**:

- **Enable Seerr**: on
- **Seerr URL**: `http://moonfin-holyarrs:5055`
- **Display Name**: `HolyArrs`

Save. Jellyfin doesn't need a restart, but **close Moonfin completely and open it again**: it only asks at launch whether requests are on.

### 4. Sign in from Moonfin

1. Open **Settings > Integrations > Moonbase Plugin** and turn on **Enable Plugin**.
2. Open **Settings > Integrations > HolyArrs** and choose an account:
   - **Local Account**, if you have a HolyArrs password. Use your HolyArrs name and password.
   - **Jellyfin Account**, if you don't. Jellyfin sign-in has to be on in HolyArrs.

Everyone signs in with their own account, and HolyArrs' own rules decide what they may request.

## Jellyfin Enhanced

This is optional, and works next to Moonfin.

**It works for one person.** The plugin holds a single key, and HolyArrs takes every request made with it as its owner's. Anyone else in Jellyfin sees "not linked" and can't request anything there.

1. Make a key with your HolyArrs name and password (bash):

   ```bash
   read -rp "HolyArrs name: " n; read -rsp "Password: " p; echo
   printf '%s\n%s\n' "$n" "$p" | podman exec -i moonfin-holyarrs /moonfin-holyarrs key; unset p
   ```

   It prints the key once. This is a limited sign-in like Moonfin's. Keys from HolyArrs' own **API Keys** page don't work here, because they can change every setting.
2. In Jellyfin, open that person's page under **Dashboard > Users**. Copy what follows `userId=` in the address, and start this program with it as `JELLYFIN_USER_ID`.
3. Open **Dashboard > Plugins > Jellyfin Enhanced** and go to the Seerr settings. Enter `http://moonfin-holyarrs:5055` as the URL and the key as the API key, then turn the Seerr integration on.

Leave the plugin's watchlist sync, user import and problem reports off: HolyArrs has nothing for them here.

## When something doesn't work

| What you see | What to do |
|---|---|
| "Disabled by your server administrator" | Check **Enable Seerr** in Moonbase, then close Moonfin completely and open it again. |
| Jellyfin Account is refused | You have a HolyArrs password, so HolyArrs wants that one. Choose **Local Account**. |
| "HolyArrs did not answer" | `HOLYARRS_URL` is wrong, or the containers aren't on the same network. |
| Signing in or requesting fails with a message about the host name | Do step 2: HolyArrs doesn't know the name in `HOLYARRS_URL`. |
| Sign-in fails for an account with two-factor sign-in | Not supported. Use an account without it. |

`podman logs moonfin-holyarrs` shows every refused or failed call. It never logs passwords, sign-ins, keys or what you searched for.

To check that Jellyfin can reach the program:

```sh
podman exec jellyfin curl -s http://moonfin-holyarrs:5055/api/v1/status
```

## Updating

Pull the image and recreate the container:

```sh
podman pull ghcr.io/dmnerd/moonfin-holyarrs:1
```

With Compose, that is `podman compose pull` and `podman compose up -d`. The quadlet above updates itself if you turn on `podman-auto-update.timer`.

The program keeps no data, so nobody has to sign in again.

## Passwords and sign-ins

The program stores nothing. It uses your password once, to get an app sign-in from HolyArrs, and hands that to Moonbase as its session cookie. Moonbase keeps it on the Jellyfin server.

An app sign-in can't reach HolyArrs' settings or people. It ends after 90 days without use, when you change your HolyArrs password, or when you remove it in HolyArrs under **My account**. HolyArrs allows 20 per person, and every sign-in from Moonfin makes a new one.

Jellyfin Enhanced's key is an app sign-in too, with the same limits. It is sent along with every call, and the program doesn't keep it.

## Development

```sh
go test -race ./...
```

There are no dependencies outside Go's standard library. To build the image yourself:

```sh
podman build -t moonfin-holyarrs .
```

Pushing a tag such as `v1.2.3` publishes the image.
