<!-- SPDX-License-Identifier: AGPL-3.0-only -->
<p align="center">
  <img src="web/public/brand/yoko-full.webp" width="220" height="220" alt="UntitledDrive">
</p>

# UntitledDrive

[简体中文](README.md) · [日本語](README.ja.md) · [English](README.en.md)

<a id="en"></a>

UntitledDrive is a self-hosted drive for organizing files, previewing images and documents, and playing audio and video in your browser. Share folders with other users on the site or create links with passwords and expiration dates. The Go backend stores metadata in PostgreSQL and files in the storage pools you configure. The web interface uses TypeScript and React.

Choose one method for a fresh installation on a single Linux x86-64 host. Run Bash as a regular user in a private terminal. Startup displays a setup token. Check the [v0.1.0 release](https://github.com/IwasakiYouko/UntitledDrive/releases/tag/v0.1.0) for your download and its matching `.sha256` file before starting. Keep existing installations and their data intact.

## Option 1 · Run the prebuilt binaries

This example targets Ubuntu 24.04 LTS. You need sudo and free ports 8080 and 8088. Use an absolute installation path of at most 75 characters containing only ASCII letters, digits, dots, underscores, hyphens and slashes. The archive includes the backend, web UI and launcher. No Docker or compilation is required.

```bash
(
  set -eu
  sudo apt-get update
  sudo apt-get install -y --no-install-recommends curl ca-certificates postgresql-16 libpq5 libsodium23 ffmpeg iproute2
  mkdir -m 700 "$HOME/untitleddrive"
  cd "$HOME/untitleddrive"
  url=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  pkg=untitleddrive-v0.1.0-linux-amd64.tar.gz
  curl -fLO "$url/$pkg"
  curl -fLO "$url/$pkg.sha256"
  sha256sum -c "$pkg.sha256"
  tar -xzf "$pkg"
  apt-get download nginx nginx-common
  for deb in nginx*.deb; do dpkg-deb -x "$deb" runtime; done
  ./start.sh
)
```

The launcher runs in the foreground. Stop it with Ctrl+C and run `~/untitleddrive/start.sh` to start it again. Nginx is unpacked locally. The app uses a private PostgreSQL 16 cluster over a local socket, leaving the system’s default database alone. Keep the entire `~/untitleddrive/data/` directory, including the database, `state/master.key`, files and backups.

## Option 2 · Start with Docker Compose

Install Docker Engine, Compose v2 with `--wait` support, and curl. The single-host template pins the v0.1.0 image digest, pulls the app and `postgres:16`, and initializes local named volumes. Keep port 8088 free and use a fresh project named `untitleddrive-compose`.

```bash
(
  set -eu
  unset COMPOSE_FILE COMPOSE_PROJECT_NAME
  existing=$(docker volume ls -q --filter label=com.docker.compose.project=untitleddrive-compose)
  test -z "$existing"
  mkdir -m 700 "$HOME/untitleddrive-compose"
  cd "$HOME/untitleddrive-compose"
  url=https://github.com/IwasakiYouko/UntitledDrive/releases/download/v0.1.0
  curl -fLO "$url/compose.min.yml"
  curl -fLO "$url/compose.min.yml.sha256"
  sha256sum -c compose.min.yml.sha256
  mv compose.min.yml compose.yml
  docker compose up -d --wait --wait-timeout 180
  docker compose logs --no-color drive | grep 'setup token ' | tail -1
)
```

From `~/untitleddrive-compose`, use `docker compose stop` and `docker compose up -d` for subsequent stops and starts. Keep the project name and the volumes containing the database, keys, files and backups. Never run `docker compose down -v` on this installation.

## First sign-in

Read the latest `setup token` in a private terminal. Open [http://127.0.0.1:8088/](http://127.0.0.1:8088/) on the same host and follow the wizard to create the first super administrator. Use a fresh token if you restart before completing setup. Keep logs private. From another terminal, check that both endpoints return HTTP 200. If readiness reports `degraded`, check the storage pools.

```bash
curl -fsS http://127.0.0.1:8088/healthz
curl -fsS http://127.0.0.1:8088/readyz
```

The default listener is loopback-only. Public access requires separate HTTPS, origin and trusted proxy configuration. Scheduled backups are off by default. Backups on the same disk cannot protect against disk failure. Media processing uses FFmpeg. This release does not guarantee AV1 software decoding or previews that depend on it. The minimal setup omits Office conversion tools. Keep sandboxing enabled.

<details>
<summary>Separate disks, offline images and adding a second disk</summary>

Use the original [Compose file](deploy/image/compose.yml) and [environment template](deploy/image/.env.example) for separate disks. Confirm the SSD and data disk are mounted before each start. Use separate directories owned by `999:999`. Verify the offline `image-linux-amd64.tar.gz` against the original `SHA256SUMS`. See the [v0.1.0 installation guide](https://github.com/IwasakiYouko/UntitledDrive/blob/v0.1.0/README.md#en) for the full instructions, including the [legacy template](deploy/compose.yml). See `runtime-sources.tar.gz` for image dependency licenses and corresponding sources. The following steps apply only to the split-disk template.

### Optional second disk

Use only a new, empty, read-only pool. Record the pool ID. Verify that no writes are in progress, that the second disk is mounted independently and that the destination does not exist. Stop `drive` and create an empty directory (`999:999`, `0700`) on the new disk. Move the original `.drive` marker with `mv -n` and verify that the old directory is empty. Never copy or recreate the marker.

In `compose.override.yml`, mount the new directory at `/var/lib/drive/bulk/<pool-id>` with `type: bind` and `bind.create_host_path: false`. Recreate the container with `docker compose up -d drive`. Verify the mount and marker and run Probe in the admin panel before enabling writes. Use the migration workflow for pools that already contain data.

</details>

## License

The project's own code is licensed under the [GNU Affero General Public License, version 3 only](LICENSE) (`AGPL-3.0-only`). When redistributing it, retain the copyright, license and warranty notices and include the license text. Mark changes and their dates and distribute modified versions under the same license. Provide complete Corresponding Source for binaries as required by the license. If your modified version supports network interaction, prominently offer remote users access to its Corresponding Source at no charge. [Third-party components](web/src/notices.ts) and [fonts](web/public/fonts/NOTICE.txt) retain their respective licenses. See also the [OFL](web/public/fonts/OFL.txt).
