# Mazzi Server (Go)

Single-binary Go backend + embedded Web UI for **Mazzi**:
- Zero external Go dependencies (pure stdlib).
- Native HTTP `Range` (`206 Partial Content`) audio streaming for **iPhone Safari** & Desktop.
- Hybrid upload API (download on your PC home IP with Mazzi Desktop, upload MP3 to VPS).
- Optional bounded server-side `yt-dlp` + `FFmpeg` download queue with `trackId` deduplication.
- Library & Playlist JSON sync matching Mazzi Desktop's exact schema.
- Built-in Web UI served at `/` via `//go:embed web/*`.

## Run locally (Windows)
Double-click `start_server.bat`, or run:
```powershell
& "C:\Program Files (x86)\Go\bin\go.exe" run .
```
Open `http://localhost:8787`.

## API Endpoints
| Method | Path | Auth | Description |
|---|---|---|---|
| `GET` | `/api/health` | Public | Server stats, storage used, `yt-dlp` & `ffmpeg` status |
| `GET` | `/api/library` | Optional | Get synced `LibraryState` |
| `PUT` | `/api/library` | Optional | Save `LibraryState` atomically |
| `GET` | `/api/tracks` | Optional | List stored audio files |
| `POST` | `/api/tracks/upload` | Optional | Multipart audio upload (`file`, optional `trackId`, `title`, `artist`, `album`, `durationMs`) |
| `GET` | `/api/stream/{id}` | Optional | Stream audio with HTTP `Range` support (`?token=...` supported for `<audio>`) |
| `DELETE` | `/api/tracks/{id}` | Optional | Delete stored audio file |
| `POST` | `/api/download` | Optional | Queue `yt-dlp` MP3 320 kbps download |
| `GET` | `/api/downloads` | Optional | List download queue jobs |

## Deploy on a VPS (Docker)
```bash
cp .env.example .env
# Edit MAZZI_API_KEY in .env
docker compose up -d --build
```
Put **Caddy** in front for automatic HTTPS:
```caddyfile
music.yourdomain.com {
    reverse_proxy localhost:8787
}
```

## Cross-compile Linux binary from Windows
```powershell
$env:GOOS="linux"; $env:GOARCH="amd64"; $env:CGO_ENABLED="0"
& "C:\Program Files (x86)\Go\bin\go.exe" build -trimpath -ldflags="-s -w" -o mazzi-server-linux .
```
