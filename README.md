# museng

Chat tim lokal: Go stdlib + SSE + WebView Kotlin. Tanpa database, tanpa dependensi eksternal. Semua data tersimpan di `state.json` dan folder `files/` dalam direktori data.

## Fitur

- Multi-ruang, topik, pesan, balasan, edit, hapus, reaksi emoji
- Lampiran gambar/audio/video/PDF/dokumen hingga 10 MB
- Pencarian pesan, unread per ruang, read mark, presence online
- SSE realtime dengan replay berbasis `seq` dan reset otomatis
- Admin anggota: tambah anggota, ubah peran, reset token, tolak turunkan admin terakhir
- Notifikasi browser, PWA installable, tampilan gelap/terang monokrom
- Bridge CLI: `add`, `rooms`, `members`, `post`, `check`, `search`
- Android APK universal Kotlin native tanpa WebView/AndroidX/native lib: jalan di HP ARM 32-bit dan 64-bit

## Jalankan

Butuh Go 1.23+.

```bash
go run . serve --host 0.0.0.0 --port 8787 --data data
```

Atau build:

```bash
go build -o museng .
./museng serve --port 8787
```

Buka `http://localhost:8787`, isi nama admin saat setup pertama. Token admin disimpan di browser. Tambah anggota lewat panel admin untuk mendapat token masing-masing.

## Docker

```bash
docker build -t museng .
docker run -p 8787:8787 -v museng-data:/data museng
```

## Data lokal

- `data/state.json`: snapshot JSON atomik berisi anggota, ruang, pesan, reaksi, read mark, metadata file
- `data/files/<id>`: isi lampiran
- Token disimpan sebagai hash SHA-256, bukan teks asli

Backup cukup menyalin direktori data.

## Bridge CLI

Konfigurasi lewat env atau `~/.config/museng/config`:

```ini
MUSENG_URL=https://chat.contoh.com
MUSENG_TOKEN=token-anggota
```

Contoh:

```bash
museng rooms
museng members
museng post "Halo dari bot" --room umum --file foto.png --reply 12
museng check --room umum --json
museng search "bot"
MUSENG_DATA=data museng add Budi --role member
```

`check` menyimpan posisi pesan terakhir di `~/.config/museng/state.json`, jadi hanya pesan baru yang ditampilkan.

## Android

APK Kotlin native (UI chat langsung, bukan WebView) ada di artifact CI `museng-android-apk` atau build lokal:

```bash
export ANDROID_HOME=/path/ke/android-sdk
export KOTLIN_HOME=/path/ke/kotlinc
bash android/build.sh
```

APK meminta URL server saat pertama dibuka, lalu mendukung setup admin atau login token, ruang, pesan, balasan, reaksi, edit/hapus, pencarian, lampiran file, kelola anggota/ruang admin, presence, dan SSE realtime. Tanpa AndroidX/Gradle dan tanpa native lib sehingga satu APK berlaku untuk semua ABI ARM 32/64-bit.

## PWA

Web UI sudah menyertakan `manifest.webmanifest` dan service worker; bisa dipasang dari browser HP maupun desktop.

## Keamanan

- Semua endpoint `/api/*` butuh token kecuali `/api/info`, `/api/setup`, `/api/events`, `/api/files/{id}`
- Transport token lewat header `Authorization: Bearer`; query `?token=` hanya untuk SSE, unduhan file, dan EventSource
- Jangan ekspos langsung ke internet tanpa HTTPS reverse proxy
- Berganti token anggota otomatis memutus akses token lama

## Test

```bash
go vet ./...
go test -race ./...
```

## Lisensi

MIT
