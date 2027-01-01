# Nodos

Nodos adalah control plane berbasis Go untuk memantau dan mengelola armada VPS Linux, container Docker, database, service systemd, source code deployment, serta endpoint API dari satu antarmuka web.

## Struktur repositori

- `cmd/nodos-server`: server utama Control Plane, REST API, WebSocket gateway, evaluator alert, serta penyaji frontend SPA melalui `go:embed`.
- `cmd/nodos-agent`: binary statis agent host Linux untuk membaca `/proc`, `cgroup`, `statfs`, Docker Engine Unix socket, systemd, cron, dan mengeksekusi perintah jarak jauh.
- `internal/`: paket inti control plane (`protocol`, `crypto`, `auth`, `security`, `posture`, `ratelimit`, `store`, `hub`, `monitor`, `api`). `posture` berisi aturan yang menilai keamanan server dan container.
- `agent/`: pengumpul telemetri host serta klien WebSocket `nodos-agent` dengan buffer offline.
- `sdk/go` dan `sdk/js`: middleware ringan untuk mengirim telemetri rute API dan pelacakan error dari aplikasi ke Nodos.
- `web/`: antarmuka React 19, TypeScript, dan Tailwind CSS v4.
- `migrations/postgres/`: skema SQL untuk PostgreSQL 16 dan TimescaleDB. Server saat ini hanya memakai SQLite, jadi skema ini belum dibaca oleh kode mana pun.

## Menjalankan dengan Docker

1. Salin berkas contoh konfigurasi, lalu isi origin yang diizinkan dan zona waktu (`TZ`):

```bash
cp .env.example .env
```

Biarkan `NODOS_ADMIN_PASSWORD` kosong. Pada start pertama Nodos membuat kata sandi acak dan menulisnya ke `/data/initial-admin-password.txt`. Berkas itu dihapus setelah kata sandi diganti dari dialog Your account (ikon orang di kanan atas).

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

- Alert bawaan: temuan keamanan kritis di server, RAM di atas 92%, disk diperkirakan penuh dalam 7 hari, sertifikat SSL habis dalam 14 hari, container unhealthy, unit systemd gagal, backup gagal atau lebih tua dari 36 jam, dan update keamanan OS yang tertunda. Notifikasi "Resolved" dikirim setelah masalah benar-benar hilang selama durasi yang sama dengan pemicunya. Selama masalah masih terbuka, jarak antar pengingat digandakan sampai paling lama sehari sekali.
- Backup database terjadwal (cron per database, default harian) untuk Postgres, MySQL/MariaDB, Redis, dan SQLite. Setiap dump diperiksa ulang sebelum dianggap berhasil, disimpan di `NODOS_BACKUP_DIR`, dipangkas ke jumlah yang diatur, dan disalin ke remote rclone jika `NODOS_BACKUP_RCLONE_REMOTE` diisi. Restore selalu membuat snapshot pengaman lebih dulu.
- Deploy per commit: agent menjalankan `git fetch`, checkout commit atau branch, lalu `docker compose up -d --build`. Jika `app_url` tidak sehat dalam batas waktu, Nodos kembali ke commit sebelumnya secara otomatis.
- Audit project berkala: checkout yang diedit langsung di server, serta dependensi rentan lewat `npm audit`, `govulncheck`, atau `pip-audit` jika alat itu terpasang di VPS. Nodos memberi tahu saat skor turun.
- Ringkasan harian pada jam yang diatur, dan halaman Inbox yang mengumpulkan semua hal yang perlu ditindaklanjuti beserta langkah perbaikannya.

Pengaturan semua pekerjaan di atas ada di halaman Settings.

## Keamanan

Halaman Security mengumpulkan temuan dari tiga sumber, masing-masing dengan langkah perbaikan:

- Server: agent memeriksa setiap 10 menit apakah root atau kata sandi boleh masuk lewat SSH, firewall dan fail2ban aktif, update otomatis menyala, ada akun tanpa kata sandi atau akun tambahan ber-uid 0, serta port yang terbuka ke jaringan. Login SSH dari alamat baru, port yang baru terbuka, dan SSH key yang baru ditambahkan masuk ke tab Events dan Inbox.
- Project: berkas yang bocor (`.env`, `.git`), HTTPS, security header, container yang privileged atau memegang Docker socket, dan port database yang terbuka ke internet.
- Akses dashboard: two-step sign-in, daftar perangkat yang sedang masuk, dan percobaan masuk yang gagal.

Di setiap server, owner dan admin bisa memperbarui daftar paket, memasang update keamanan saja, atau memasang semua update (apt dan dnf). Pemasangan berjalan di unit systemd `nodos-os-update` yang terpisah dari agent, lognya ada di `/var/log/nodos-os-update.log`, dan server tidak dinyalakan ulang otomatis. Update Docker akan memulai ulang semua container di server itu. Tombol ini tidak tersedia jika agent berjalan di dalam container.

Tab Trends di halaman Alerts menampilkan jumlah insiden per hari selama 7 atau 30 hari, perbandingan dengan periode sebelumnya, dan masalah yang paling sering berulang.

Temuan yang memang disengaja bisa diberi Accept risk dengan alasan dan batas waktu. Temuan itu berhenti memicu alert, dan keputusannya tercatat di audit log.

Sesi disimpan di server, jadi perangkat bisa dikeluarkan satu per satu dari Your account. Lima kata sandi salah dari alamat yang sama mengunci alamat itu selama 15 menit. Hitungannya ada di memori dan hilang saat server dimulai ulang. Saat two-step sign-in dinyalakan, Nodos memberi kode pemulihan sekali pakai untuk dipakai jika ponsel hilang.

Jika Nodos berada di belakang reverse proxy, isi `NODOS_TRUSTED_PROXIES` dengan alamat proxy itu. Tanpa nilai yang benar, semua pengunjung terlihat berasal dari alamat proxy.

## Memperbarui dari versi sebelumnya

- Semua pengguna perlu masuk sekali lagi, karena sesi lama tidak terdaftar di server.
- Perbarui agent di setiap VPS supaya pemeriksaan server berjalan. Pendaftarannya tetap dipakai:

```bash
curl -fsSL https://nodos.example.com/install.sh | sudo sh -s -- --update
```

- Profil `agent` di `docker-compose.yml` sekarang memasang `/etc` dan `/var/log` host secara read-only untuk membaca setelan SSH dan riwayat login.
- Agent 1.3.0 dibutuhkan untuk tombol update, daftar SSH key, dan angka CPU yang benar di VPS berbasis LXC. Di sana `/proc/stat` menghitung beban mesin induk, jadi agent membaca cgroup.
- Menyimpan berkas compose dari dashboard sekarang hanya untuk owner dan admin, karena isi berkas itu bisa memberi akses root ke server.
- Audit log yang lebih tua dari 365 hari dihapus otomatis. Ubah angkanya di Settings, atau isi 0 untuk menyimpan semuanya.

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
