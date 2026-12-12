# Nodos

Nodos adalah control plane berbasis Go untuk memantau dan mengelola armada VPS Linux, container Docker, database, service systemd, source code deployment, serta endpoint API dari satu antarmuka web.

## Struktur repositori

- `cmd/nodos-server`: server utama Control Plane, REST API, WebSocket gateway, evaluator alert, serta penyaji frontend SPA melalui `go:embed`.
- `cmd/nodos-agent`: binary statis agent host Linux untuk membaca `/proc`, `cgroup`, `statfs`, Docker Engine Unix socket, systemd, cron, dan mengeksekusi perintah jarak jauh.
- `internal/`: paket inti control plane (`protocol`, `crypto`, `auth`, `security`, `ratelimit`, `store`, `hub`, `monitor`, `api`).
- `agent/`: pengumpul telemetri host serta klien WebSocket `nodos-agent` dengan buffer offline.
- `sdk/go` dan `sdk/js`: middleware ringan untuk mengirim telemetri rute API dan pelacakan error dari aplikasi ke Nodos.
- `web/`: antarmuka React 19, TypeScript, dan Tailwind CSS v4.
- `migrations/postgres/`: skema SQL opsional untuk PostgreSQL 16 dan TimescaleDB.

## Menjalankan dengan Docker

1. Salin berkas contoh konfigurasi dan ubah kata sandi admin serta origin yang diizinkan:

```bash
cp .env.example .env
```

2. Jalankan Control Plane (`nodos-server`):

```bash
docker compose up -d
```

3. Untuk ikut menjalankan `nodos-agent` pada host yang sama, buat token enrollment lewat modal Connect VPS atau API lalu jalankan:

```bash
NODOS_BOOTSTRAP_TOKEN=<TOKEN> docker compose --profile agent up -d
```

4. Untuk mendaftarkan VPS Linux lain ke Nodos, buka menu Connect VPS pada dashboard, sesuaikan Control Plane Public URL (`NODOS_PUBLIC_URL`), lalu jalankan perintah `curl .../install.sh` pada VPS target. Server otomatis menyediakan biner `/downloads/nodos-agent-linux-amd64` dan `/downloads/nodos-agent-linux-arm64`.

## Menjalankan dan menguji di lokal

Bangun antarmuka serta kedua biner Go:

```bash
make build
```

Jalankan rangkaian analisis statis dan seluruh pengujian dengan race detector:

```bash
go vet ./...
go test -race -count=1 ./...
```

Jalankan server lokal (port default `:8080`, data di `./data`):

```bash
./bin/nodos-server --addr :8080 --data-dir ./data
```
