# Mainstream Cloud Drives Setup Guide (Tier 3)

All Tier 3 cloud remotes **should enable `--encrypt`** so cloud providers only ever store client-side `BKG1` AES-256-GCM ciphertext. Sensitive snapshots (`.env`, private keys, tokens) are automatically blocked (exit code `20`) if you attempt to push them to an unencrypted cloud remote.

---

## Comparison Matrix

| Backend Type | Best For | Auth / Setup | Atomic GC Lock | Notes |
| :--- | :--- | :--- | :---: | :--- |
| `icloud` | macOS users with iCloud Drive | Automatic (`~/Library/Mobile Documents/com~apple~CloudDocs/BakGuard`) | No | Hydrates `.icloud` stubs via `brctl download` |
| `gdrive-sync` | Desktop with Google Drive for Desktop | Automatic (`~/Library/CloudStorage/GoogleDrive-*/My Drive/BakGuard`) | No | Zero OAuth setup; desktop client handles sync |
| `gdrive` | Headless/cross-platform direct Drive API | OAuth2 PKCE (`drive.file` or `drive.appdata`), BYO Desktop OAuth client | No | Resumable uploads `>5 MiB`; **not interoperable with `gdrive-sync`** |
| `onedrive-sync` | Desktop with OneDrive app | Automatic (`~/Library/CloudStorage/OneDrive-*` or `~/OneDrive*`) | No | Zero OAuth setup; desktop client handles sync |
| `onedrive` | Headless/SSH/cross-platform Graph API | OAuth2 Device Code Flow (`personal` AppFolder or `business` M365) | No | Works cleanly over SSH; chunked upload `>4 MiB` |
| `webdav` | Nextcloud, Nutstore (坚果云), OpenList | Username + `--password-env` or Bearer token | Yes (`If-None-Match: *`) | Recursive `MKCOL` collection creation |
| `s3` | AWS S3, Backblaze B2, Cloudflare R2, MinIO | Access key + `AWS_SECRET_ACCESS_KEY` / `--password-env` | Yes (`If-None-Match: *`) | Pure Go SigV4, path-style default |
| `rclone` | 70+ providers (Dropbox, Box, Mega, etc.) | Existing `rclone config` remote | No | Shells out to `rclone` CLI (`rcat`, `cat`, `lsjson`) |

> **GC on Desktop Sync Remotes:** `icloud`, `gdrive-sync`, and `onedrive-sync` are eventually consistent across devices. `bakguard gc --remote <name>` refuses to run on them unless `--force-single-host` (or `force_single_host: true` in `config.yaml`) is set when you guarantee only one host runs GC.

---

## 1. iCloud Drive (`--type icloud`, macOS)

BakGuard auto-discovers `~/Library/Mobile Documents/com~apple~CloudDocs/BakGuard` when `--path` is omitted, and transparently hydrates evicted `.<name>.icloud` placeholder stubs via `brctl download` during `sync pull`, `restore`, or `verify`:

```bash
bakguard remote add icloud \
  --type icloud \
  --encrypt \
  --init

bakguard remote test icloud
bakguard sync push --remote icloud
```

To use a custom subfolder inside iCloud Drive, pass `--path "~/Library/Mobile Documents/com~apple~CloudDocs/MyBackups"`.

---

## 2. Google Drive: Desktop Sync (`gdrive-sync`) vs Native API (`gdrive`)

> **CRITICAL:** `gdrive-sync` and `gdrive` are **distinct, non-interoperable remotes**:
> - `gdrive-sync` writes regular files to your local Google Drive for Desktop mount folder.
> - `gdrive` uses Google Drive REST API v3 with least-privilege non-sensitive scopes (`drive.file` or `drive.appdata`), which only grant visibility to files created by your OAuth `client_id`—not files uploaded by Google Drive for Desktop.
> Pick one mode per Drive repository!

### Option A: Google Drive Desktop Sync (`--type gdrive-sync`)

Zero OAuth setup when Google Drive for Desktop is installed:

```bash
bakguard remote add gdrive-desktop \
  --type gdrive-sync \
  --encrypt \
  --init
```

Auto-discovers `~/Library/CloudStorage/GoogleDrive-*/My Drive/BakGuard` (or `~/Google Drive/My Drive/BakGuard`).

### Option B: Google Drive Native REST API v3 (`--type gdrive`, PKCE)

Requires creating a **Desktop app** OAuth 2.0 Client in Google Cloud Console (enabling the **Google Drive API**). Using `drive.file` (default) or `drive.appdata` avoids Google's restricted-scope verification:

1. In Google Cloud Console → **APIs & Services → Credentials → Create Credentials → OAuth client ID → Application type: Desktop app**.
2. Register the remote with your `client_id` and `client_secret`:
   ```bash
   bakguard remote add gdrive-api \
     --type gdrive \
     --client-id "YOUR_CLIENT_ID.apps.googleusercontent.com" \
     --client-secret "YOUR_CLIENT_SECRET" \
     --scope drive.file \
     --path "BakGuard" \
     --encrypt
   ```
   - `--scope drive.file` (default): creates a visible `BakGuard` folder (override name with `--path`) containing only files created by BakGuard.
   - `--scope drive.appdata`: stores objects in the hidden application data folder (`appDataFolder`).
3. Authorize via browser PKCE loopback (`127.0.0.1:0`):
   ```bash
   bakguard auth login gdrive-api
   bakguard auth status gdrive-api
   bakguard remote test gdrive-api
   ```
   On first `sync push --remote gdrive-api`, BakGuard initializes `repo.json` automatically if not yet initialized.

---

## 3. OneDrive: Desktop Sync (`onedrive-sync`) vs Native Graph API (`onedrive`)

### Option A: OneDrive Desktop Sync (`--type onedrive-sync`)

Auto-discovers `~/Library/CloudStorage/OneDrive-*` or `~/OneDrive*`:

```bash
bakguard remote add onedrive-desktop \
  --type onedrive-sync \
  --encrypt \
  --init
```

### Option B: OneDrive Native Microsoft Graph API (`--type onedrive`, Device Code Flow)

Uses RFC 8628 **OAuth 2.0 Device Code Flow**, which prints a short URL and code you can approve from any phone or laptop—ideal for headless servers over SSH.

1. Register an app in **Microsoft Entra ID → App registrations**:
   - Enable **Allow public client flows** (`Mobile and desktop applications`).
   - Supported account types: **Personal Microsoft accounts** (for `personal`) or **Organizational directory** (for `business`).
   - API permissions (Delegated):
     - Personal: `Files.ReadWrite.AppFolder` and `offline_access`
     - Business (M365): `Files.ReadWrite` and `offline_access`
2. Register and authenticate:
   - **Personal OneDrive** (default `--account-type personal`, uses `Files.ReadWrite.AppFolder offline_access`):
     ```bash
     bakguard remote add onedrive-personal \
       --type onedrive \
       --account-type personal \
       --client-id "YOUR_AZURE_APP_CLIENT_ID" \
       --encrypt

     bakguard auth login onedrive-personal
     ```
   - **Microsoft 365 Business / SharePoint OneDrive** (`--account-type business`, stores under `/Apps/BakGuard`):
     ```bash
     bakguard remote add onedrive-work \
       --type onedrive \
       --account-type business \
       --tenant-id "YOUR_TENANT_ID" \
       --client-id "YOUR_AZURE_APP_CLIENT_ID" \
       --encrypt

     bakguard auth login onedrive-work
     ```
3. Inspect or revoke tokens anytime:
   ```bash
   bakguard auth status
   bakguard auth logout onedrive-personal
   ```

---

## 4. WebDAV (Nutstore / Nextcloud / OpenList)

```bash
export WEBDAV_PASSWORD="your-app-specific-password"

bakguard remote add nextcloud \
  --type webdav \
  --endpoint "https://cloud.example.com/remote.php/dav/files/alice" \
  --prefix "BakGuard" \
  --username "alice" \
  --password-env WEBDAV_PASSWORD \
  --encrypt \
  --init
```

You can also authenticate with a Bearer token using `--token-env` or `--token-file`.

---

## 5. `rclone` Bridge (70+ Providers)

If you already have an `rclone` remote configured (e.g., `dropbox:`, `box:`, `b2:`, `mega:`):

```bash
# Verify rclone sees your remote
rclone lsd mydropbox:

# Register in BakGuard (always enable --encrypt)
bakguard remote add dropbox-rc \
  --type rclone \
  --rclone-remote "mydropbox:" \
  --prefix "BakGuard" \
  --encrypt \
  --init
```
