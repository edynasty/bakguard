# AIO / Homelab / NAS Setup Guide (Tier 2 + Offload)

BakGuard supports a two-stage AIO deployment path:

1. **Stage A (Zero-Deploy)**: Point BakGuard directly at an existing NAS/homelab storage protocol (`sftp`, `webdav`, `s3`, or `mount` over SMB/NFS)—no server process required on the NAS.
2. **Stage B (Zero-Migration Upgrade to `bakguard server`)**: Later, launch `bakguard server` via Docker Compose or systemd directly against that **exact same directory** to gain HTTP API v1, an embedded Web UI, SQLite FTS5 cross-machine search, scoped Bearer tokens, server-side GC, and automated server-to-cloud offload.

---

## Stage A: Zero-Deploy AIO Remotes

Choose whichever protocol your PVE host, fnOS, Synology/TrueNAS, or Linux homelab already exposes:

### Option 1: SFTP (Recommended Zero-Deploy Default)

Uses SSH public-key authentication (`~/.ssh/id_ed25519` or `ssh-agent`) and `known_hosts` verification (`BAKGUARD_SSH_PASSPHRASE` if your SSH key has a passphrase):

```bash
bakguard remote add aio-sftp \
  --type sftp \
  --host 192.168.1.50 \
  --port 22 \
  --user bakguard \
  --key-path ~/.ssh/id_ed25519 \
  --path /srv/bakguard \
  --encrypt \
  --init

bakguard remote test aio-sftp
bakguard sync push --remote aio-sftp
```

### Option 2: S3-Compatible (MinIO / RustFS / Garage)

```bash
export AWS_SECRET_ACCESS_KEY="your-minio-secret-key"

bakguard remote add aio-s3 \
  --type s3 \
  --endpoint http://192.168.1.50:9000 \
  --bucket bakguard \
  --region us-east-1 \
  --username minioadmin \
  --password-env AWS_SECRET_ACCESS_KEY \
  --encrypt \
  --init
```

### Option 3: WebDAV (NAS / OpenList / Caddy / Nginx WebDAV)

```bash
export AIO_WEBDAV_PASS="your-webdav-password"

bakguard remote add aio-dav \
  --type webdav \
  --endpoint https://nas.tailnet.ts.net/dav \
  --prefix bakguard \
  --username bakguard \
  --password-env AIO_WEBDAV_PASS \
  --encrypt \
  --init
```

### Option 4: Mounted SMB / NFS (`--type mount`)

If your NAS share is mounted locally (for example `/Volumes/NAS/bakguard` on macOS or `/mnt/nas/bakguard` on Linux):

```bash
bakguard remote add aio-mount \
  --type mount \
  --path /Volumes/NAS/bakguard \
  --encrypt \
  --init
```

---

## Stage B: Zero-Migration Upgrade to `bakguard server`

Because `bakguard server` operates directly on the standard CAS layout (`repo.json`, `blobs/sha256/...`, `manifests/<host_id>/<snapshot_id>.json`), you can point `data_dir` at an existing Stage A directory **with zero data conversion**.

### Startup Mode Auto-Detection (`Mode 1` vs `Mode 2`)

At startup, `bakguard server` inspects `data_dir/repo.json` and your config:

| Existing `data_dir` State | Server Config Keys | Startup Mode | Capabilities & Security Semantics |
| :--- | :--- | :--- | :--- |
| **Fresh directory** (no `repo.json`) | Neither `at_rest_keyfile` nor `repo_keyfile` | **Mode 2 (`indexed`, plaintext)** | Plain wire API + unencrypted disk; FTS5 search, Web UI, server GC. |
| **Fresh directory** (no `repo.json`) | `at_rest_keyfile` set | **Mode 2 (`indexed`, encrypted at rest)** | Plain wire API over TLS/Tailscale; server encrypts blobs/manifests at rest with `at_rest_keyfile`; FTS5 search, Web UI, server GC. |
| **Existing unencrypted AIO dir** | Neither keyfile set | **Mode 2 (`indexed`, plaintext)** | Automatically reindexes existing manifests into `server-index.db`. |
| **Existing Mode 1 E2E encrypted AIO dir** | Neither keyfile set (no `repo_keyfile`) | **Mode 1 (`opaque-relay`)** | **Zero-knowledge server**: clients encrypt/decrypt locally; server stores/relays ciphertext blobs & manifests without decrypting. Search/reindex/GC endpoints return `opaque-relay` error (`409 Conflict`), and cloud offload copies ciphertext raw without re-encryption! |
| **Existing Mode 1 E2E encrypted AIO dir** | `repo_keyfile` set to shared `aio.key` | **Mode 1 (`indexed`, trusted server)** | Server decrypts manifests to build FTS5 search index & Web UI, runs server GC, and can re-encrypt when offloading to cloud targets. Wire uploads from clients remain Mode 1 encrypted. |

> **Important:** `at_rest_keyfile` is for fresh Mode 2 server-managed repositories; `repo_keyfile` is for unlocking an existing client-encrypted Mode 1 AIO directory.

---

## Deploying with Docker Compose (PVE / fnOS / NAS)

### 1. Prepare Directory & Configuration

If `ghcr.io/edynasty/bakguard:latest` is not yet published to GHCR (or you are deploying from source), build and tag the image locally from the repository root first:

```bash
cd /path/to/bakguard
docker build -f deploy/Dockerfile -t ghcr.io/edynasty/bakguard:latest .
```

*(Alternatively, you can run `docker compose -f deploy/docker-compose.yml up -d --build` from the repository root—or `docker compose up -d --build` inside `deploy/`—after creating `deploy/data` and `deploy/server.yaml`, because `deploy/docker-compose.yml` sets `build.context: ..` relative to `deploy/`.)*

Then prepare a standalone runtime directory (e.g., `~/bakguard-server`):

```bash
mkdir -p ~/bakguard-server/data ~/bakguard-server/credentials
cd ~/bakguard-server

# Copy templates from this repository
cp /path/to/bakguard/deploy/docker-compose.yml .
cp /path/to/bakguard/deploy/server.example.yaml server.yaml
```

Ensure `./data` is writable by container UID/GID `1000` (`bakguard`):

```bash
sudo chown -R 1000:1000 ./data
```

### 2. Generate Scoped Bearer Tokens

On any machine with the `bakguard` CLI (human-only command):

```bash
bakguard server token create --name macbook --scopes read,write --host-prefix macbook-
bakguard server token create --name admin-ops --scopes read,write,admin
```

Paste the generated `tokens:` YAML snippet into `server.yaml`. Only the SHA-256 `token_hash` is stored on the server; save the raw `bkg_...` token in your client's password manager or `~/.config/bakguard/credentials/aio.token` (`chmod 0600`).

### 3. Start the Container

By default, `deploy/docker-compose.yml` binds `${BAKGUARD_BIND:-127.0.0.1}:8787:8787` so it is never accidentally exposed unencrypted on `0.0.0.0` LAN interfaces.

- **Localhost + Tailscale Serve (Recommended)**:
  ```bash
  docker compose up -d
  tailscale serve --bg 8787
  ```
  Tailscale Serve terminates HTTPS (`https://nas.your-tailnet.ts.net`) automatically and forwards to `127.0.0.1:8787`.

- **LAN Reverse Proxy (Caddy / Nginx / Traefik)**:
  Keep `BAKGUARD_BIND=127.0.0.1` and proxy HTTPS from Caddy/Nginx to `127.0.0.1:8787`.

- **Native TLS Inside Container**:
  Mount your cert/key into `/etc/bakguard/credentials/`, set `tls_cert_file` and `tls_key_file` in `server.yaml`, and optionally set `BAKGUARD_BIND=192.168.1.50` if binding a specific LAN/Tailscale IP. (Note: the built-in `HEALTHCHECK` probes `http://127.0.0.1:8787/api/v1/health`, so disable or override `healthcheck` in Compose if enabling native TLS directly in the container.)

### 4. Register the Server Remote on Client Machines

```bash
# Save your Bearer token to a 0600 file
printf '%s\n' 'bkg_your_generated_token' > ~/.config/bakguard/credentials/aio.token
chmod 0600 ~/.config/bakguard/credentials/aio.token

# Mode 2 (HTTPS/Tailscale Serve private server) — allow sensitive snapshots via --trust-private
bakguard remote add aio \
  --type server \
  --server-url https://nas.your-tailnet.ts.net \
  --token-file ~/.config/bakguard/credentials/aio.token \
  --trust-private

# Or Mode 1 (E2E client-encrypted over server remote)
bakguard remote add aio-e2e \
  --type server \
  --server-url https://nas.your-tailnet.ts.net \
  --token-file ~/.config/bakguard/credentials/aio.token \
  --encrypt \
  --keyfile ~/.config/bakguard/credentials/aio.key

bakguard remote test aio
```

---

## Deploying with Systemd (Bare-Metal Linux / LXC)

```bash
# 1. Install static binary
sudo install -m 0755 dist/bakguard-linux-amd64 /usr/local/bin/bakguard

# 2. Create service user and directories
sudo useradd --system --home-dir /var/lib/bakguard --shell /usr/sbin/nologin bakguard
sudo mkdir -p /var/lib/bakguard /etc/bakguard/credentials
sudo chown -R bakguard:bakguard /var/lib/bakguard /etc/bakguard/credentials
sudo chmod 0700 /etc/bakguard/credentials

# 3. Install hardened unit & config (readable by bakguard user: root:bakguard 0640 or bakguard:bakguard 0600)
sudo cp deploy/server.example.yaml /etc/bakguard/server.yaml
# Edit /etc/bakguard/server.yaml: set listen_addr: "127.0.0.1:8787" and data_dir: "/var/lib/bakguard"
sudo chown root:bakguard /etc/bakguard/server.yaml
sudo chmod 0640 /etc/bakguard/server.yaml

sudo cp deploy/systemd/bakguard-server.service /etc/systemd/system/bakguard-server.service
sudo systemctl daemon-reload
sudo systemctl enable --now bakguard-server
sudo systemctl status bakguard-server
```

---

## Server-to-Cloud Offload & Disaster Recovery Kit

### Periodic Encrypted Cloud Offload

Add an `offload:` section to `server.yaml`. BakGuard **refuses to start** if any offload target does not have `remote.encrypt: true` (unless started with `--no-offload`).

- **In `indexed` mode**: The server uses `syncer.Push` with each target's `key_file` or `passphrase_env` to encrypt and replicate all snapshots additively on `interval` (default `15m`).
- **In `opaque-relay` mode**: The server performs a raw ciphertext copy of `blobs/` and `manifests/`, requiring the target cloud repository to already be initialized with the **exact same `key_id`** (otherwise the target is safely skipped without leaking plaintext).

### Exporting the Disaster-Recovery Kit

Before you ever need it, export a `0600` JSON recovery kit containing your `at_rest_key`, `repo_key`, and sanitized offload remote configs + DEKs (excluding server Bearer tokens):

```bash
bakguard server export-recovery-kit \
  --config /etc/bakguard/server.yaml \
  --out ~/bakguard-recovery-kit.json
```

Store `bakguard-recovery-kit.json` offline in a password manager or encrypted USB drive. With that file, you can reconstruct `offload.key` on a brand-new machine and `bakguard sync pull` directly from your Tier 3 cloud bucket even if your entire AIO/NAS hardware is lost.
