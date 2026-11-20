# Guide

## Dashboard

- **Sites**: each site shows a status dot, its PHP version and badges
  (HTTPS, Subdomains, Parked, Nginx). A hint shows the likely cause of a
  404 or a 502, with a fix button. The "⋯" menu opens the project in your
  editor or terminal, shares the site with a public URL, and shows the
  access log and the Laravel log.
- **Services**: Caddy, each PHP version, Pure-FTPd, wildcard domains and
  Nginx. Start, stop and restart each one. The "⋯" menu opens the config
  files and the log. "Add a PHP version" installs another PHP.
- **Databases**: databases, caches, search and storage. Choose a version and
  install it. Create databases and users, copy the `.env` lines, and open a
  shell.
- **Mail**: Mailpit catches the mail that your apps send.
- **FTP**: virtual FTP users, each with a home folder.
- **Dumps**: `dump()` and `dd()` output from your apps, for each request.
- **Logs**: live logs for Caddy, each site (access and Laravel), each PHP
  version and each service.
- **Settings**: start at login, the editor and terminal apps, ports, the
  theme (System, Light, Dark or High contrast), tools, and backup.

Every action in the dashboard also has a command. Run `benchtop help` for
the list.

## Sites

A site has one or more domains, a root folder, a PHP version (or none, for
static files) and options:

- **HTTPS**: Caddy makes a certificate from the Benchtop local CA. Run
  `benchtop trust` one time.
- **Subdomains**: `*.acme.test` goes to `acme.test` too. This needs
  wildcard domains.
- **Web server**: Caddy (the default) or Nginx.
- **Extra**: text that goes into the site block, for Caddy or for Nginx.

### Parked folders

Park a folder (`benchtop park ~/Projects`) and each project folder in it
gets `<name>.test`, with subdomains on. Benchtop checks the folders every 5
seconds. It skips hidden folders, `node_modules` and `vendor`.

A parked site is not saved in the config. If you edit it, Benchtop saves it
as a normal site with your settings. A saved site for the same project or
domain always wins.

A new parked folder never opens a password dialog by itself. If its domain
is not in `/etc/hosts`, the site row shows a **Sync /etc/hosts** button. With
wildcard domains on, no hosts change is necessary.

### Nginx

Caddy keeps ports 80 and 443 and sends the requests for an Nginx site to
Nginx on `127.0.0.1:8081`. For an Nginx site, the Extra field holds Nginx
text, for example `location` blocks.

### Wildcard domains

"Wildcard domains" on the Services page runs a small DNS server in Benchtop.
It answers `127.0.0.1` for every name that ends in `.test`, or in the
endings that you choose. The first start writes `/etc/resolver/test` with
your password. After that, new sites under those endings need no
`/etc/hosts` change. Stop it to remove the resolver files.

## PHP

Each PHP version runs its own PHP-FPM on
`/tmp/benchtop-php<version>.sock`, for example `/tmp/benchtop-php82.sock`.
`benchtop start` starts only the versions that a site uses.

- **Install a version**: "Add a PHP version" on the Services page, or
  `benchtop install php-8.4`. Benchtop uses Homebrew core first, and the
  `shivammathur/php` tap for older versions (7.4, 8.0) and previews.
- **Extensions**: the "Extensions" item in the "⋯" menu of a PHP card, or
  `benchtop ext install 8.2 xdebug`. Benchtop turns an extension on with its
  own file in `conf.d` and never changes `php.ini`. Xdebug starts only when
  a request asks for it, so normal requests stay fast.
- **Config files**: open `php.ini` and `php-fpm.conf` from the "⋯" menu.
  Restart that PHP version after a change.

### Which PHP runs in the terminal

`benchtop php`, `benchtop composer` and `benchtop which` choose in this
order:

1. The site that holds the current folder.
2. `.php-version` in the project, for example `8.2`.
3. `composer.json`: `config.platform.php`, then the oldest installed version
   that matches `require.php`.
4. The newest installed PHP.

## Node

`benchtop node`, `benchtop npm` and `benchtop npx` choose in this order:

1. `.nvmrc` or `.node-version`. Values such as `20`, `v20.11.1`, `lts/*` and
   `lts/iron` work.
2. `engines.node` in `package.json`: the newest installed version that
   matches.
3. The `node` on your `PATH`.

Benchtop finds Node from nvm, fnm and Homebrew. It puts the chosen version
first in `PATH`, so the scripts that npm starts use the same Node.

## Services

| Service | Usual port | Notes |
| --- | --- | --- |
| MySQL, MariaDB | 3306 | Many versions side by side. A random root password goes in your Keychain. |
| PostgreSQL | 5432 | Many versions side by side. |
| MongoDB | 27017 | From the `mongodb/brew` tap. |
| Redis, Valkey | 6379 | Valkey is the open-source Redis. |
| Memcached | 11211 | |
| Meilisearch | 7700 | Development mode, no key. |
| Typesense | 8108 | From the `typesense/tap` tap. The API key is `benchtop`. |
| SeaweedFS | 8333 | S3 storage with a `local` bucket. Any key works. |
| Mailpit | 1025 | The inbox is on the SMTP port plus 7000 (8025). |

If the usual port is in use, for example by Docker, a service gets the
next free port the first time it starts, and keeps it. Two versions of a
service never get the same port. **Change port** in the "⋯" menu sets
another one.

"Start all" and start at login start the services that were running when
you last stopped them.

### Versions and updates

A service that is not installed has a version menu. An installed card has
**Install another version** in its "⋯" menu. Benchtop asks Homebrew for the
versions once a day.

When Homebrew has a newer version, the card shows **Update available** and
an **Upgrade** button. Benchtop upgrades with Homebrew and restarts the
service if it was running. A new build of the same version does not count.
Settings has **Check for updates**.

## Share a site

**Share with a public URL** in the "⋯" menu of a site (or
`benchtop share ID|DOMAIN`) gives the site a URL such as
`https://quiet-river-1234.trycloudflare.com`. Use it to show your work to a
client, or to test a webhook. Anyone with the URL can open the site, so stop
it when you are done: **Stop** under the site, or `benchtop unshare ID|DOMAIN`.
`benchtop shares` lists the shared sites.

- Benchtop runs a Cloudflare quick tunnel (`cloudflared`). It needs no
  Cloudflare account. The first share installs `cloudflared` with Homebrew.
- The URL changes each time you share. "Stop all" stops all shares.
- Caddy must run. The public URL also works for an HTTPS site.
- Caddy serves the site on the public host name too, and PHP gets
  `HTTPS=on` for it. Laravel and Symfony then make `https://` links to the
  public host, with no change to the app. If `APP_URL` is used for a link,
  the link goes to the local domain.
- The log of a share is `share-<site id>` on the Logs page.

## Dumps

Turn on **Catch dump() and dd()** on the Dumps page, or run
`benchtop dumps on`. The dumps of Laravel and Symfony apps then show on the
Dumps page, not in the page or the JSON response. The page groups the dumps
of one request, with the newest request first. Click the file name to open
the file in your editor.

- It works with `symfony/var-dumper` 5.2 or newer (Laravel 8.x with a recent
  install, and Laravel 9 and newer). An older version keeps the dumps in the
  page. The Dumps page names the sites with an older version.
- PHP code that does not use var-dumper does not change.
- The dashboard must run. When it does not run, dumps show in the page as
  usual.
- `dd()` stops the request, so the browser gets an empty page with status
  500. The dump is on the Dumps page.
- Dumps from the command line (`php artisan`, tests) stay in the terminal.
- The dashboard keeps the newest 300 dumps in memory. **Clear** removes them.

How it works: Caddy (or Nginx) gives PHP `VAR_DUMPER_FORMAT=server` and
`VAR_DUMPER_SERVER=127.0.0.1:9919`. var-dumper then sends each dump to the
dashboard, the same way as `php artisan dump-server`. A small PHP script
reads each dump with the var-dumper of the project. Set `dumpsPort` in
`config.json` to use another port.

## The Laravel log

A site with `storage/logs/laravel.log` (or a daily `laravel-<date>.log`) has
**Laravel log** in its "⋯" menu. It opens the newest log file on the Logs
page, live. On the command line: `benchtop logs laravel-<site id>`.

## AI tools (MCP)

`benchtop mcp` is a Model Context Protocol server. AI coding tools can use it
to read the state of your local stack. It only reads: it cannot start, stop
or change anything.

| Tool | What it gives |
| --- | --- |
| `status` | Services, versions and state |
| `sites` | Sites, folders, PHP versions, problems and public URLs |
| `php_for_folder` | The PHP and Node versions for a project folder, and why |
| `list_logs`, `read_log` | Log names, and the end of a log (also `laravel-<site id>`) |
| `service_env` | The `.env` lines for a database or service |
| `recent_dumps` | The newest `dump()` output (dumps on, dashboard running) |

Add it to a tool that reads an MCP config file:

```json
{
  "mcpServers": {
    "benchtop": { "command": "benchtop", "args": ["mcp"] }
  }
}
```

With Claude Code: `claude mcp add benchtop -- benchtop mcp`. If the tool
does not find `benchtop`, use the full path (`which benchtop`).

## Start at login

Start at login is off by default. Turn it on in Settings and choose what
starts. Benchtop then adds `~/Library/LaunchAgents/dev.benchtop.login.plist`,
which runs `benchtop start --login` one time when you log in. Turn it off
to remove the file.

## Backup

`benchtop backup FILE` (or Settings, Backup) saves the sites, the settings
and the FTP users. `benchtop restore FILE` adds them on another Mac. The file
has no database data and no Keychain passwords.

## How it works

All data is in `~/.benchtop`. Set `BENCHTOP_HOME` to use another folder.

| Path | Content |
| --- | --- |
| `config.json` | Sites and settings. This is the source of truth. |
| `caddy/Caddyfile` | Made from `config.json`. Do not edit it. Use the Extra field of a site. |
| `caddy/data` | Caddy certificates and the local CA. |
| `php/<version>/php-fpm.conf` | Made once. You can edit it. |
| `ftp/pureftpd.passwd` | FTP virtual users, managed with `pure-pw`. |
| `services/<id>/` | Config and data for each database and service. |
| `logs/` | Caddy, site, FTP, service, share, Homebrew, PECL, dashboard and login logs. |

`config.json` has a format `version`. A newer Benchtop moves an older config
to its format and keeps the old file as `config.json.v<N>.bak`.

- **Caddy** runs as your user on ports 80 and 443 (macOS lets normal users
  use these ports). Its admin API is on `localhost:2099`. Site changes
  reload Caddy with no downtime.
- **PHP-FPM, databases and services** run as your user.
- **Pure-FTPd** runs as root, because it uses port 21 and chroot. FTP users
  are virtual users. Their files belong to your macOS user.
- **/etc/hosts**: Benchtop keeps a marked block with the site domains.
  `*.localhost` domains need no entry.

Only these tasks need your password, through the macOS password dialog:
changes to `/etc/hosts`, starting and stopping FTP, trusting the HTTPS CA,
and the `/etc/resolver` files for wildcard domains.

The dashboard listens on `127.0.0.1` only. It refuses requests with another
`Host` header, and write requests need an `X-Benchtop` header, so other web
sites cannot control it.
