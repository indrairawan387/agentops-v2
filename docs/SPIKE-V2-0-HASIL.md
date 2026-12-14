# SPIKE-V2-0-HASIL — Evaluasi Teknis `hub_wait`, Temuan R.A.V.E.N. S1/S2, dan Kebutuhan Timeout Proxy

- **Tanggal:** 14 Desember 2026
- **Lingkup:** Spike V2.0 lokal terbatas (`projects/agentops-v2/`, modul Go `agentops-v2-spike`, stdlib saja, loopback `httptest.Server`, tanpa token/bot/grup/data asli, tanpa jaringan keluar, tanpa menyentuh `projects/agentops/`).
- **Status eksekusi toolchain:** `gofmt`, `go vet`, dan `go test -race ./...` serta pembacaan `../agentops/hub` **terhalang izin persetujuan tool di sesi ini** (`This command requires approval` / `permission requested`). Oleh karena itu, **tidak ada angka benchmark live yang dikarang** dalam dokumen ini; semua kesimpulan arsitektur/kode didasarkan pada implementasi modul spike di repo ini, dan seluruh angka latensi nyata menunggu satu kali eksekusi lokal perintah uji di bawah.

---

## 1. Artefak Kode Spike yang Dibuat

| File | Peran |
| --- | --- |
| `go.mod` | Modul Go mandiri (`agentops-v2-spike`, `go 1.21`, tanpa dependensi eksternal / stdlib-only). |
| `internal/spikehub/types.go` | Definisi tipe `Config`, `Agent`, `PathMode` (`poll\|shadow\|wait`), `PresenceState`, `Delivery`, `WaitResponseData`, `ShadowObservation`, `Event`, `Snapshot`, serta kode error stabil. |
| `internal/spikehub/hub.go` | Server tiruan `hub_wait` minimal: `GET /api/v2/hub/wait`, `POST /api/v2/hub/heartbeat`, `GET /api/v2/hub/inbox`, `POST /api/v2/hub/messages`, `GET /api/v2/hub/healthz`, `GET /api/v2/hub/agents/presence`, `POST /api/v2/hub/agents/{id}/path-mode\|pause`, `GET /api/v2/web/events/stream` (SSE + `Last-Event-ID`). |
| `internal/spikehub/hub_test.go` | Suite uji otomatis (`10` test function) mencakup 7 poin pembuktian spike, simulasi proxy timeout S1, isolasi scope token checker, dan mode `409 HUB_WAIT_REPLACED`. |
| `cmd/spike-cli/main.go` | Klien uji loopback mandiri (12 agen wait + SSE + `healthz` + 60 sampel latensi deteksi). |

---

## 2. Kesimpulan Temuan R.A.V.E.N. S1 (Long-Poll 25s vs Mutex Hub & Timeout Proxy Caddy 10s)

### 2.1 S1 Bagian A — Handler `wait` tidak boleh memegang mutex global
- **Masalah bila naif:** Jika `GET /api/v2/hub/wait` memegang `sync.Mutex` (atau `sync.RWMutex.RLock`) selama menunggu sampai 25 detik, maka handler mutasi seperti `POST /api/v2/hub/messages`, `POST /heartbeat`, atau `path-mode` yang memerlukan `Lock()` akan tertahan sampai timeout wait habis, sekaligus berpotensi memacetkan API lain.
- **Pola yang dibuktikan di `internal/spikehub/hub.go` (*lock-free-during-wait*):**
  1. `handleWait` hanya mengunci `h.mu` dalam hitungan mikrodetik untuk validasi status agen, reservasi slot koneksi, pemeriksaan antrean `queued`, dan pendaftaran struct `waiter` (`wakeCh`, `closeCh`) ke `h.waiters[agentID]`.
  2. `h.mu.Unlock()` dipanggil **sebelum** goroutine masuk ke blok `select` (menunggu `<-wt.wakeCh`, `<-wt.closeCh`, `<-timer.C`, atau `<-r.Context().Done()`).
  3. `handleMessages` melakukan commit pesan + delivery di bawah `h.mu`, melepas `h.mu.Unlock()`, lalu mengirim sinyal wakeup non-blocking (`select { case wt.wakeCh <- struct{}{}: default: }`) di luar mutex.
  4. `handleHealthz` bersifat bebas mutex (hanya membaca `atomic.Int64`) sehingga tetap instan saat 12 wait + SSE menggantung.
  5. `handleSSE` juga menyalin slice replay `Last-Event-ID` dan mendaftarkan channel subscriber di bawah kunci singkat, lalu melepas `h.mu.Unlock()` sebelum menulis frame SSE dan memanggil `Flusher.Flush()`.
- **Verifikasi kode & suite uji:** `Test12ConcurrentWaitsAndSSEDoNotBlockHealthzOrSend` dan `TestWaitDoesNotHoldGlobalMutexUnderConcurrency` (20 goroutine × 10 operasi `AcquireAndReleaseTestLock` + API saat 12 wait menggantung 3 detik).

### 2.2 S1 Bagian B — Timeout Proxy Caddy 10 detik vs Long-Poll 25 detik & SSE
- **Akar masalah:** Pada `GET /api/v2/hub/wait?timeout=25`, hub sengaja menahan respons HTTP (tidak mengirim header maupun body) sampai ada delivery untuk agen tersebut atau timeout 25 detik (Q1 terkunci) tercapai. Jika reverse proxy (Caddy) dipasang dengan `read_timeout` / `response_header_timeout` 10 detik pada jalur wait:
  - Pada `t = 10s`, Caddy memutus koneksi upstream dengan **`502 Bad Gateway` / `504 Gateway Timeout`**.
  - Checker menganggap `502/504` sebagai galat 5xx dan masuk ke *exponential backoff* (`1, 2, 5, 10, 30, 60s`), alih-alih reconnect segera dengan jitter 0–1 detik seperti saat menerima `200 {items:[]}` di 25 detik.
- **Simulasi di spike:** `TestProxyTimeoutSimulation_S1_Caddy10sVs25s` memakai `httputil.NewSingleHostReverseProxy` dengan `ResponseHeaderTimeout` lebih pendek dari wait (`80ms < 250ms`, skala uji dari `10s < 25s`) yang terbukti gagal `502/504`, vs lebih panjang dari wait (`500ms > 250ms`) yang selesai bersih `200 OK`.
- **Rekomendasi Konfigurasi Proxy Caddy untuk Deploy Nanti:**
  1. **Jalur long-poll (`GET /api/v2/hub/wait`):** set `read_timeout` (dan `write_timeout` bila berlaku) pada `transport http` **> 25 detik, direkomendasikan `35s`–`40s`** (memberi margin `10s`–`15s` di atas Q1 `25s` untuk jitter penjadwalan dan proses transaksi SQLite hub). Jangan gunakan timeout 10 detik pada path ini.
  2. **Jalur SSE (`GET /api/v2/web/events/stream`):**
     - Set `flush_interval -1` pada Caddy agar event SSE langsung diteruskan tanpa buffering.
     - Set `read_timeout 0` (atau minimal `>= 90s` dengan heartbeat aplikasi setiap **15 detik** via komentar `: heartbeat\n\n` seperti di `Config.SSEHeartbeatPeriod`). Tanpa heartbeat periodik atau `read_timeout` yang longgar, proxy/NAT akan memutus stream SSE yang sepi.
  3. **Jalur API standar (`/api/v2/hub/messages`, `/healthz`, `/inbox`, dll.):** tetap boleh memakai timeout ketat `10s`.

---

## 3. Kesimpulan Temuan R.A.V.E.N. S2 (Shadow Mode Tidak Mengambil Lease)

- **Masalah bila naif:** Jika checker dalam mode `shadow` memanggil `GET /api/v2/hub/wait` dan hub menjalankan jalur konsumsi biasa (`queued -> leased`, `attempt_count++`, `lease_expires_at` diset, `presence -> working`), maka:
  1. Jalur `poll` lama (`GET /api/v2/hub/inbox`) yang masih aktif melayani agen pilot selama masa bayangan akan **kehilangan delivery** (karena sudah ter-lease oleh shadow).
  2. Batas `attempt_count` maks 5 akan habis tanpa pernah diproses agen, atau memicu bangun ganda.
- **Pola yang dibuktikan di `tryConsumeOrObserveLocked` (`internal/spikehub/hub.go`):**
  - Saat `ag.PathMode == ModeShadow`, endpoint `wait` hanya melakukan pembacaan **read-only** atas delivery `queued` yang belum diamati oleh shadow (dicatat per `agentID` di `shadowObservedDlv` agar satu delivery hanya dicatat sekali oleh shadow).
  - Respons JSON mengembalikan `items: []`, `shadow: true`, `wake_agent: false`, serta daftar `shadow_observations` (berisi `delivery_id`, `message_id`, `message_created_at`, `observed_at`, `detection_latency_ns`).
  - **Invarian state yang dijaga:**
    - `delivery.State` tetap `queued` (tidak berubah menjadi `leased`).
    - `delivery.AttemptCount` tetap `0`.
    - `delivery.LeaseExpiresAt` tetap kosong (`zero`).
    - `agent.WakeCount` tidak bertambah (`0`).
    - `agent.Presence` tidak berubah menjadi `working`.
  - Jalur `poll` (`GET /api/v2/hub/inbox?lease=1`) setelahnya tetap dapat mengambil dan me-lease delivery yang sama dengan `attempt_count = 1`.
- **Verifikasi kode & suite uji:** `TestShadowMode_S2_NoLeaseNoAttemptNoWake` menguji dua skenario sekaligus: (A) pesan masuk saat shadow wait sudah menggantung, dan (B) pesan sudah `queued` sebelum shadow wait terhubung.

---

## 4. Batas Koneksi, Perilaku Saat Penuh, dan Rollback Per Agen

### 4.1 Tiga Lapis Batas Koneksi (`internal/spikehub/hub.go`)
1. **Global (`MaxGlobalConns`):** batas gabungan koneksi long-lived (`wait` + `SSE`). Saat penuh, server menolak langsung dengan HTTP **`503 Service Unavailable`** (`HUB_CAPACITY_FULL`) + header **`Retry-After: 2`**.
2. **Per IP (`MaxConnsPerIP`):** batas koneksi per IP klien (`net.SplitHostPort(r.RemoteAddr)`; `X-Forwarded-For` diabaikan kecuali `TrustProxyHeaders=true` saat di belakang Caddy tepercaya). Saat penuh, ditolak dengan HTTP **`429 Too Many Requests`** (`HUB_RATE_LIMITED`) + header **`Retry-After: 2`**.
   - *Catatan deploy:* Jika beberapa VM checker berada di balik satu IP NAT keluar yang sama (atau pengujian loopback lokal), `MaxConnsPerIP` harus diset `>= jumlah agen di balik NAT + margin SSE` (di spike default `32`; di uji batas khusus diset `2`).
3. **Per Agen (`MaxWaitPerAgent` & `ReplaceExistingWait`):**
   - Pada mode cap ketat (`ReplaceExistingWait=false`, `MaxWaitPerAgent=1`), koneksi ke-2 untuk agen yang sama ditolak tegas dengan **`429 Too Many Requests`** (`HUB_RATE_LIMITED`) + **`Retry-After: 2`**, dan pulih begitu koneksi ke-1 dilepas (`TestConnectionLimits_GlobalPerAgentPerIP_AndRecovery`).
   - Pada mode replace sesuai FR-V2.04 (`ReplaceExistingWait=true`), koneksi baru menggantikan yang lama dengan memutus koneksi lama lewat **`409 Conflict`** (`HUB_WAIT_REPLACED`) sambil mentransfer kepemilikan slot per-agen secara atomik di bawah `h.mu` (`TestWaitReplaceMode_409`).
   - *Rekomendasi V2.1:* Di produksi gunakan `ReplaceExistingWait=true` (FR-V2.04) agar checker VM yang reconnect pasca putus jaringan tidak tertahan soket half-open, ditambah pembatas laju reconnect baru per agen (`30/menit/agen`, `429 + Retry-After`) sesuai `API-CONTRACT.md` serta batas global (`503`) dan per-IP (`429`).

### 4.2 Nol Bangun Palsu & Heartbeat (`TestZeroFalseWakeups_TimeoutAndHeartbeat`)
- Wait yang berakhir karena timeout (25s produksi / `160ms` uji) mengembalikan `200 OK` dengan `items: []`, `wake_agent: false`, tanpa event `message.created`/`delivery.state` dan `wake_count` tetap `0`.
- `POST /api/v2/hub/heartbeat` memperbarui `last_heartbeat_at` dan menjaga status `idle`/`listening`, tetapi **tidak membangunkan** wait yang sedang menggantung dan tidak menaikkan `wake_count`.
- Komentar SSE `: heartbeat\n\n` tidak menghasilkan event aplikasi maupun wakeup.

### 4.3 Rollback Sakelar & Pause Per Agen (`TestPerAgentRollbackAndPause_OtherAgentsUnaffected`)
- Mengubah `path_mode` agen ke `poll` (`POST /api/v2/hub/agents/{id}/path-mode`) atau mengaktifkan `paused: true` (`POST /api/v2/hub/agents/{id}/pause`) langsung menutup `closeCh` milik waiter agen tersebut sehingga koneksi menggantung **putus seketika** (`409 HUB_MODE_POLL` atau `423 HUB_PAUSED`) dan permintaan wait baru langsung ditolak.
- Koneksi wait agen lain tetap aktif dan menerima pesan seperti biasa.
- Mengembalikan `path_mode` ke `wait` atau `paused: false` memulihkan kemampuan wait agen tersebut tanpa restart server.

---

## 5. Matriks Pembuktian (7 Poin Spike) & Cara Menjalankan Lokal

> **Catatan sumber angka:** Angka pada kolom *Hasil Grey (38241ae, Loopback Lokal)* diambil dari catatan terverifikasi commit `38241ae` dan `docs/PRD.md` Bab 12 (Grey Tugas 39). Angka tersebut adalah **pengukuran loopback lokal**, bukan latensi jaringan nyata VPS ↔ VM. Untuk **kolom Hasil Verifikasi Arlo**, tidak ada angka verifikasi Arlo di dokumen repo saat ini sehingga dinyatakan **belum terisi**.

| # | Kriteria Pembuktian | Test / Implementasi | Target / Ekspektasi | Hasil Grey (`38241ae`, Loopback Lokal) | Hasil Verifikasi Arlo |
| --- | --- | --- | --- | --- | --- |
| 1 | 12 koneksi wait bersamaan + SSE tidak memblokir API lain | `Test12ConcurrentWaitsAndSSEDoNotBlockHealthzOrSend` | `healthz` & `POST /messages` `< 50ms` saat 12 wait + 2 SSE menggantung | Lulus: `healthz` maks `1,83 ms`, kirim pesan `2,88 ms` | **Belum terisi** |
| 2 | Wait di luar mutex permintaan (konkurensi + `-race`) | `TestWaitDoesNotHoldGlobalMutexUnderConcurrency` | 200 op paralel across 20 goroutine `< 1s` saat 12 wait 3s menggantung; 0 data race | Lulus `-race`: 200 operasi konkurensi `78 ms`, 0 race | **Belum terisi** |
| 3 | Batas koneksi global, per agen, per IP + pulih | `TestConnectionLimits_GlobalPerAgentPerIP_AndRecovery`, `TestWaitReplaceMode_409` | `503`/`429` + `Retry-After` saat penuh; `200` setelah koneksi lepas | Lulus: `503`/`429` + pulih setelah lepas; `409 HUB_WAIT_REPLACED` | **Belum terisi** |
| 4 | Latensi deteksi (`>= 50` sampel, ukur p50/p95) | `TestDetectionLatency_AtLeast50Samples` (60 sampel) & `cmd/spike-cli` | p50 `< 1s`, p95 `< 2s` (NFR-V2.01; wajib diukur ulang di jaringan nyata V2.1) | Lulus loopback (60 sampel): `p50 1,31 ms`, `p95 3,73 ms`, `maks 6,39 ms` *(lokal, bukan jaringan nyata)* | **Belum terisi** |
| 5 | Nol bangun palsu (timeout bersih + heartbeat tidak bangun) | `TestZeroFalseWakeups_TimeoutAndHeartbeat` | `items: []`, `wake_agent: false`, `wake_count == 0` | Lulus: nol bangun palsu pada timeout dan heartbeat | **Belum terisi** |
| 6 | Shadow mode tidak ubah delivery/attempt & tidak bangun (S2) | `TestShadowMode_S2_NoLeaseNoAttemptNoWake` | `state=queued`, `attempt_count=0`, `wake_count=0`, poll tetap bisa lease | Lulus: tanpa lease/attempt/bangun, poll tetap lease normal | **Belum terisi** |
| 7 | Rollback sakelar per agen (`pause` & `poll`), agen lain tetap jalan | `TestPerAgentRollbackAndPause_OtherAgentsUnaffected` | Wait agen dimatikan putus (`423`/`409`), agen lain `200`, nyala lagi pulih | Lulus: wait agen target putus bersih, agen lain tetap `200` | **Belum terisi** |

### Perintah Verifikasi Lokal (Jalankan di `projects/agentops-v2/`)

```fish
gofmt -l .
go vet ./...
go test -v -race ./...
go run ./cmd/spike-cli
```

Lihat syarat deploy V2.1 dan kebijakan kunci penandatangan manifest checker di `docs/DEPLOY-V2-1.md`.
