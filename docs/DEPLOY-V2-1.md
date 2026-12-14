# DEPLOY-V2-1 — Syarat Deploy & Gerbang Pilot 4 Agen Inti

Dokumen ini mencatat syarat deploy V2.1 yang mengikat sebelum rollout ke VPS/VM. **Dokumen ini adalah catatan syarat deploy (bukan eksekusi deploy).**

---

## 1. Konfigurasi Timeout Reverse Proxy (Wajib S1)

Timeout long-poll `hub_wait` terkunci adalah **25 detik** (Q1). Proxy tidak boleh memakai timeout standar 10 detik pada jalur wait dan stream:

| Jalur | Timeout Proxy Minimum | Ketentuan Tambahan |
| --- | --- | --- |
| `GET /api/v2/hub/wait` | **`>= 35 detik`** (disarankan `35s–40s`) | Margin `10s–15s` di atas `25s` agar timeout kosong kembali `200 {items:[]}`, bukan `502/504` |
| `GET /api/v2/web/events/stream` | **Idle `>= 120 detik`** | Set `flush_interval -1` (tanpa buffering) + heartbeat SSE aplikasi setiap `15s` |
| Jalur API standar (`/messages`, `/healthz`, `/inbox`, dll.) | Tetap ketat (`10s`) | Menjaga API standar cepat gagal bila bermasalah |

## 2. Target Latensi Jaringan Nyata (Gerbang Pilot Bayangan)

- Angka spike V2.0 (`p50 1,31 ms`, `p95 3,73 ms`, commit `38241ae`) adalah pengukuran **loopback lokal**, bukan jaringan nyata.
- Syarat lolos pilot V2.1 di jaringan nyata VPS hub ↔ VM checker:
  - **Latensi deteksi nyata `p95 < 2 detik`**, **`p50 < 1 detik`** (diukur dari commit pesan di hub sampai checker menerima ID pada mode `shadow`).
  - **Nol bangun palsu** (`wake_agent: false` pada timeout, heartbeat, dan shadow).
  - **Nol lease / attempt / wake** pada mode `shadow` sebelum beralih ke `wait`.

## 3. Urutan Pilot Bayangan dan Aktif Satu per Satu

Pilot hanya mencakup 4 agen inti (`pixel`, `camisado`, `grey`, `arlo`):

1. **Pilot bayangan (`shadow`) pada `pixel` dulu:**
   - Aktifkan `path_mode = shadow` khusus `pixel` via kredensial admin tercatat laptop (wajib `reason`, diaudit).
   - Bandingkan waktu deteksi `shadow_observations` terhadap jalur `poll` 60 detik pada pesan yang sama.
   - Pastikan delivery tetap diambil jalur `poll` (`attempt_count` tidak bertambah dari shadow).
2. **Aktif (`wait`) satu per satu:**
   - Pindahkan **`pixel`** dari `shadow` ke `wait`, amati kestabilan, presence `listening`/`working`, dan reconnect backoff+jitter.
   - Baru lanjut satu per satu: **`camisado`** → **`grey`** → **`arlo`**.
   - Jangan menyalakan 8 agen lainnya pada tahap V2.1 (itu bagian rollout bertahap V2.6 per Q6).

## 4. Rotasi Token dan Penyimpanan Rahasia VM

- Setiap agen yang berpindah ke jalur `wait` wajib **rotasi token** (`checker` scope `hub_wait` + `agent` scope `agent`).
- Token checker hanya disimpan pada file rahasia VM berizin **`0600`** (atau secret store VM):
  - Binary checker menolak file token yang bisa dibaca/ditulis group atau other (`mode & 0077 != 0`).
  - Token dilarang masuk argumen proses CLI, log, database, INBOX/OUTBOX, chat, atau repo Git.

## 5. Kebijakan Kunci Penandatangan & Rollback Binary Checker (Wajib S4)

- **Tidak ada kunci rahasia atau kunci penandatangan produksi di dalam repo Git.**
- Private key penandatangan rilis (`Ed25519`) disimpan di vault rilis operator di luar repo.
- Public key penandatangan (`Ed25519`) disuntikkan ke VM checker lewat environment/konfigurasi aman (`AGENTOPS_CHECKER_RELEASE_PUBKEY` atau `--release-pubkey`).
- Sebelum start/update, binary checker (`cmd/checker`) memverifikasi:
  1. Semver tertanam binary cocok dengan `manifest.version`.
  2. Tanda tangan `Ed25519` manifest valid terhadap `AGENTOPS_CHECKER_RELEASE_PUBKEY`.
  3. SHA-256 binary yang berjalan cocok dengan `manifest.sha256`.
  - Gagal salah satu → binary menolak start / menolak update, versi lama tetap berjalan.
- Heartbeat mengirim `checker_version` + `checker_binary_hash`; hub menolak versi di bawah minimum (`min_checker_version`) dengan `403 HUB_CHECKER_VERSION` dan mencatat audit.
- **Rollback binary:** versi binary + manifest sebelumnya tetap disimpan di VM; rollback cukup mengarahkan kembali ke binary + manifest versi sebelumnya (yang memenuhi `min_checker_version`) tanpa mengubah token agen atau `path_mode`.

## 6. Rollback ke `poll` (Per Agen)

- Jika agen pilot bermasalah di jalur `wait`, admin laptop menjalankan `POST /api/v2/hub/agents/{id}/path-mode` dengan `mode: "poll"` dan `reason` wajib.
- Hub langsung memutus koneksi wait agen tersebut (`409 HUB_MODE_POLL`), menolak wait baru untuk agen itu, mencatat ke `audit_events` rantai hash, dan jalur `poll` 60 detik langsung melayani kembali tanpa mengganggu agen lain.

## 7. Cermin Telegram & Sistem Lama Tetap Jalan

- Selama seluruh tahap pilot V2.1, **hub v1**, **jalur poll 60 detik cadangan**, **dashboard lokal**, dan **cermin Telegram (`agentops_camisado_bot` / grup topik)** tetap hidup berdampingan dan tidak dimatikan.
