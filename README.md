# Nodos

Nodos adalah control plane berbasis Go untuk memantau dan mengelola armada VPS Linux, container Docker, database, service systemd, source code deployment, serta endpoint API dari satu antarmuka web.

## Struktur repositori

- `cmd/nodos-server`: server utama Control Plane, REST API, WebSocket gateway, evaluator alert, serta penyaji frontend SPA melalui `go:embed`.
- `cmd/nodos-agent`: binary statis agent host Linux untuk membaca `/proc`, `cgroup`, `statfs`, Docker Engine Unix socket, systemd, cron, dan mengeksekusi perintah jarak jauh.
- `internal/`: paket inti control plane (`protocol`, `crypto`, `auth`, `security`, `ratelimit`, `store`, `hub`, `monitor`, `api`).
- `agent/`: pengumpul telemetri host serta klien WebSocket `nodos-agent` dengan buffer offline.
- `sdk/go` dan `sdk/js`: middleware ringan untuk mengirim telemetri rute API dan pelacakan error dari aplikasi ke Nodos.
- `web/`: antarmuka React 19, TypeScript, dan Tailwind CSS v4.
- `migrations/postgres/`: skema SQL untuk PostgreSQL 16 dan TimescaleDB. Server saat ini hanya memakai SQLite, jadi skema ini belum dibaca oleh kode mana pun.

## Menjalankan dengan Docker

1. Salin berkas contoh konfigurasi, lalu isi origin yang diizinkan dan zona waktu (`TZ`):

```bash
cp .env.example .env
```

Biarkan `NODOS_ADMIN_PASSWORD` kosong. Pada start pertama Nodos membuat kata sandi acak dan menulisnya ke `/data/initial-admin-password.txt`. Berkas itu dihapus setelah kata sandi diganti dari halaman Account.

2. Jalankan Control Plane (`nodos-server`):

```bash
docker compose up -d
```

3. Untuk ikut menjalankan `nodos-agent` pada host yang sama, buat token enrollment lewat modal Connect VPS atau API lalu jalankan:

```bash
NODOS_BOOTSTRAP_TOKEN=<TOKEN> docker compose --profile agent up -d
```

4. Untuk mendaftarkan VPS Linux lain ke Nodos, buka menu Connect VPS pada dashboard, sesuaikan Control Plane Public URL (`NODOS_PUBLIC_URL`), lalu jalankan perintah `curl .../install.sh` pada VPS target. Server otomatis menyediakan biner `/downloads/nodos-agent-linux-amd64` dan `/downloads/nodos-agent-linux-arm64`.

## Yang berjalan sendiri setelah setup

Setelah VPS terhubung dan satu kanal notifikasi diisi di Settings (Telegram, Discord, Slack, atau webhook), Nodos menjalankan pekerjaan rutin berikut tanpa perlu dibuka:

- Alert bawaan: RAM di atas 92%, disk diperkirakan penuh dalam 7 hari, sertifikat SSL habis dalam 14 hari, container unhealthy, unit systemd gagal, backup gagal atau lebih tua dari 36 jam, dan update keamanan OS yang tertunda. Notifikasi "Resolved" dikirim saat masalah hilang.
- Backup database terjadwal (cron per database, default harian) untuk Postgres, MySQL/MariaDB, Redis, dan SQLite. Setiap dump diperiksa ulang sebelum dianggap berhasil, disimpan di `NODOS_BACKUP_DIR`, dipangkas ke jumlah yang diatur, dan disalin ke remote rclone jika `NODOS_BACKUP_RCLONE_REMOTE` diisi. Restore selalu membuat snapshot pengaman lebih dulu.
- Deploy per commit: agent menjalankan `git fetch`, checkout commit atau branch, lalu `docker compose up -d --build`. Jika `app_url` tidak sehat dalam batas waktu, Nodos kembali ke commit sebelumnya secara otomatis.
- Audit project berkala: checkout yang diedit langsung di server, serta dependensi rentan lewat `npm audit`, `govulncheck`, atau `pip-audit` jika alat itu terpasang di VPS. Nodos memberi tahu saat skor turun.
- Ringkasan harian pada jam yang diatur, dan halaman Inbox yang mengumpulkan semua hal yang perlu ditindaklanjuti beserta langkah perbaikannya.

Pengaturan semua pekerjaan di atas ada di halaman Settings.

## Menjalankan dan menguji di lokal

Bangun antarmuka serta kedua biner Go:

```bash
make build
```

Jalankan analisis statis (Windows dan Linux) dan seluruh pengujian:

```bash
make vet
go test -count=1 ./...
```

Agent hanya berjalan di Linux. Di Windows, uji paket agent lewat WSL atau CI.

Jalankan server lokal (port default `:8080`, data di `./data`):

```bash
./bin/nodos-server --addr :8080 --data-dir ./data
```
