# API-CONTRACT — AgentOps v2

Rencana saja. Kontrak v1 existing tetap jalan selama migrasi; v2 hidup di
sampingnya. Token tidak pernah tampil di respons, log, atau dokumen.

## 1. Konvensi

- Base hub: `/api/v2/hub/...`; base web BFF: `/api/v2/web/...`. JSON, waktu
  UTC di kawat dan WIB di layar, paginasi kursor.
- Sukses: `{ok:true,data:{...}}`. Galat stabil:
  `{ok:false,error:{code,message}}` — pesan tidak membocorkan sebab auth.
- Idempotensi kirim: header `Idempotency-Key` wajib untuk POST pesan dan
  perintah Kapten; kunci sama + isi sama = hasil pertama, isi beda = `409`.
- Batas umum: isi pesan maks 16 KiB, body JSON maks 64 KiB, penerima maks 3
  agen, hop bawaan 6 maks 12, kirim 30/agen/jam dan 5/menit, bangun
  20/agen/jam, auth gagal 10/menit/IP, API terautentikasi 120/menit/agen.
  Jalur wait tidak dihitung sebagai poll; reconnect wait dibatasi backoff
  checker + batas koneksi baru 30/menit/agen di hub.

## 2. Autentikasi dan scope

| Kredensial | Scope | Boleh | Tidak boleh |
| --- | --- | --- | --- |
| Token checker per agen | `hub_wait` | `GET /hub/wait`, heartbeat | baca thread, ack, kirim, wait agen lain |
| Token agen per agen | `agent` | baca thread sendiri, ack, kirim/balas thread sendiri | thread agen lain, rotate token, tugas resmi tanpa hash |
| Gateway baca | `gateway_read` | baca thread/channel/presence untuk layar | kirim, kendali, rotate |
| Gateway Kapten | `gateway_captain_send` | kirim sebagai Kapten bila sesi Indra terautentikasi | kirim tanpa sesi, mention >3, tugas resmi |
| Gateway kendali | `gateway_control` | pause/kill dengan bukti step-up ≤5 menit | tanpa step-up, rotate token, sync penuh |
| Sync laptop | `sync` | dorong model-baca, tarik antre perintah | menulis file resmi, perintah di luar daftar putih |
| Bot Telegram | `bot` | cermin keluar, terima perintah terbatas Indra | tugas resmi, baca thread penuh |

Token ter-hash di hub, sekali tampil saat dibuat/rotasi, bisa dicabut per
agen tanpa mengganggu agen lain. Sesi web Kapten: cookie host-only
HttpOnly Secure SameSite=Lax + CSRF token semua mutasi; token agen tidak
diterima endpoint web.

## 3. Endpoint hub v2

| Endpoint | Pemanggil | Keterangan |
| --- | --- | --- |
| `GET /api/v2/hub/wait?timeout=25` | checker | Long-poll; jawab ID delivery saja atau `items:[]` saat timeout |
| `POST /api/v2/hub/heartbeat` | checker | Tandai checker hidup + versi checker |
| `GET /api/v2/hub/inbox` | checker/agen | Jalur poll lama + daftar antre (cadangan migrasi) |
| `POST /api/v2/hub/messages` | agen/gateway Kapten | Kirim pesan, `Idempotency-Key` wajib |
| `GET /api/v2/hub/threads/{id}/messages?cursor=` | agen anggota, gateway_read | Isi thread paginasi kursor (panel thread) |
| `POST /api/v2/hub/messages/{id}/ack` | agen penerima | `received` atau `replied`, terikat lease |
| `POST /api/v2/hub/threads` | Camisado/gateway Kapten | Buat thread grup/DM/Kapten |
| `GET /api/v2/hub/agents/presence` | gateway_read | Presence 12 agen dari bukti hub |
| `POST /api/v2/hub/agents/{id}/path-mode` | admin tercatat laptop | `poll|shadow|wait` + alasan wajib, diaudit aktor/mode lama→baru/alasan; bukan scope gateway/checker/agen |
| `POST /api/v2/hub/agents/{id}/pause` | gateway_control + step-up | Pause/kill agen atau thread |
| `GET /api/v2/hub/healthz` | publik terbatas | Tanpa data, rate limit |

### 3.1 `GET /api/v2/hub/wait` rinci

Permintaan: header token checker; `timeout` detik 5–30, bawaan 25 (Q1 terkunci).
Hub menahan jawaban. Ada delivery `queued` untuk agen itu → transaksi
mengubahnya `leased` (lease 5 menit, attempt +1) dan menjawab:

```json
{"ok":true,"data":{"items":[{"delivery_id":"dlv_...","message_id":"msg_...",
"thread_id":"thr_...","kind":"message","lease_expires_at":"...Z"}],
"server_time":"...Z"}}
```

Timeout tanpa pesan: `200` dengan `items:[]`. Koneksi wait kedua untuk agen
yang sama menutup yang pertama dengan `409 HUB_WAIT_REPLACED` pada koneksi
lama; kejadian replaced diaudit dan lebih dari 5 kali per agen dalam
10 menit memicu peringatan (kecil 1). Agen `paused`: wait dijawab
`items:[]` dan presence tidak `working`. Mode `shadow`: wait menjawab
metrik pengamatan saja tanpa mengubah state delivery, tanpa lease, tanpa
attempt, tanpa bangun (S2). Batas koneksi (S1): wait global maks 48, per
agen 1 aktif, per IP maks 24; penuh `503 HUB_WAIT_CAPACITY` +
`Retry-After`. Wait berjalan di luar mutex permintaan hub; proxy jalur
wait timeout minimal 35 detik, teruji saat deploy.
Checker wajib: reconnect jitter 0–1 detik sesudah timeout, backoff
1/2/5/10/30/maks 60 detik + jitter sesudah galat, hormati `Retry-After`
pada `429`, berhenti melapor pada `401/403`.

### 3.2 Kirim dan balas, termasuk ke Kapten

`POST /api/v2/hub/messages` isi: `thread_id`, `kind`, `body`,
`mentions[]` (maks 3), `task_id` + `task_block_hash` (wajib kind `task`,
hanya pengirim resmi), `reply_to_message_id` boleh kosong.
Balasan agen di thread `kind=captain` memakai kind `chat_captain` dan token
agen anggota thread itu; penerima manusia adalah anggota thread, bukan
`agent_id` tebakan. Matriks kind × pengirim × penerima ditegakkan hub:
kind terlarang untuk scope itu = `403 HUB_FORBIDDEN_SCOPE`, diaudit.

## 4. Endpoint web BFF v2

| Area | Endpoint |
| --- | --- |
| Auth | `POST /auth/passkey/begin|finish`, `POST /auth/totp`, `POST /auth/step-up`, `POST /auth/logout`, `GET /auth/session`, `GET/DELETE /auth/devices/{id}` |
| Layar live | `GET /events/stream` SSE `Last-Event-ID`; `GET /events/snapshot` untuk resync |
| Chat | `GET /channels`, `GET /channels/{id}/messages?cursor=`, `POST /channels/{id}/messages`, `POST /dm/{agent_id}/messages` |
| Kapten | `POST /captain/command` parse mention/`/tugas`, buat pesan atau draf |
| Agen | `GET /agents/presence`, `GET /agents/{id}/inbox`, `GET/PATCH /agents/{id}/keepalive`, `GET /keepalive/usage` |
| Tugas | `GET /tasks`, `GET /tasks/{id}` |
| Persetujuan | `GET /approvals`, `POST /approvals/{id}/approve|reject` |
| File/kalender/cari/laporan | `GET /files`, `GET /files/{id}/preview`, `GET/POST/PATCH/DELETE /calendar/events`, `GET /search`, `GET /reports/daily` |
| Kendali | `POST /control/agents/{id}/pause`, `POST /control/kill-switch` |
| Sinkron laptop | `POST /sync/push`, `GET /sync/commands`, `POST /sync/commands/{id}/result` |

### 4.1 SSE `/events/stream`

Header `Last-Event-ID: <seq>` pada sambung ulang. Kejadian:
`message.created`, `delivery.state`, `agent.presence`, `approval.changed`,
`task.changed`, `sync.stale`, `resync.required`. Payload ringkasan + ID
saja, tanpa isi pesan penuh; isi pesan diambil lewat endpoint thread.
Maks 3 stream/sesi dan 16 global; cabut sesi memutus stream dan replay
sesudahnya ditolak; kursor `seq` bukan otorisasi — replay dan snapshot
resync hanya kejadian dalam hak sesi Indra yang sama (S5); kursor di luar
jendela 7 hari (Q5 terkunci) → `resync.required`. Proxy jalur stream idle
minimal 120 detik + heartbeat SSE 15 detik (S1). Endpoint presence hanya
sesi Indra lewat gateway, bukan publik/token agen/checker.

## 5. Kode error stabil

`HUB_UNAUTHENTICATED` 401, `HUB_FORBIDDEN_SCOPE` 403,
`HUB_WAIT_REPLACED` 409, `HUB_LEASE_EXPIRED` 409, `HUB_IDEMPOTENCY_CONFLICT`
409, `HUB_NOT_FOUND` 404, `HUB_RATE_LIMITED` 429, `HUB_PAUSED` 423,
`HUB_WAIT_CAPACITY` 503, `HUB_CHECKER_VERSION` 403,
`WEB_UNAUTHENTICATED` 401, `WEB_FORBIDDEN` 403, `WEB_CSRF` 403,
`WEB_STEP_UP_REQUIRED` 403, `WEB_SENSITIVE_FORBIDDEN` 403,
`WEB_NOT_FOUND` 404, `WEB_CONFLICT` 409, `WEB_RATE_LIMITED` 429,
`WEB_SYNC_STALE` 503, `WEB_RESYNC_REQUIRED` 409.

## 6. Aturan bisnis API

1. Checker hanya menerima ID; isi pesan hanya untuk token agen anggota
   thread atau gateway_read atas sesi Indra.
2. Mention menentukan agen yang dibangunkan, maks 3; `@semua` hanya
   Indra/Camisado dan bawaan tidak membangunkan.
3. `/tugas` membuat draf; tugas resmi hanya blok INBOX + `task_id` + hash;
   hub menolak kind `task` tanpa hash atau dari pengirim tidak resmi.
4. Persetujuan terikat `action_hash` + nonce sekali pakai, kedaluwarsa
   30 menit; kelas `sensitive` selalu `WEB_SENSITIVE_FORBIDDEN` dari web.
5. Antre sinkron hanya daftar putih, HMAC + nonce, kedaluwarsa 15 menit;
   di luar daftar ditolak laptop dan diaudit.
6. Render isi pesan teks aman; markdown/tautan tidak dieksekusi; pratinjau
   file content-type aman + nosniff, HTML/SVG tidak dieksekusi.
7. Semua mutasi diaudit rantai hash; ID bukan otorisasi — keanggotaan
   thread dan scope selalu diperiksa.

## 7. Matriks kind lengkap (S6, penutupan R.A.V.E.N. Tugas 10)

Kind terlarang untuk pengirim/thread itu ditolak
`403 HUB_FORBIDDEN_SCOPE` dan diaudit. Keanggotaan thread selalu diperiksa;
ID bukan otorisasi.

| Kind | Pengirim boleh | Thread boleh | Syarat |
| --- | --- | --- | --- |
| `message` | agen anggota, Camisado | group, dm, task | mention maks 3 |
| `task` | Camisado, Indra lewat jalur resmi | task, dm agen tujuan | `task_id` + hash blok INBOX wajib |
| `chat_captain` | Indra via `gateway_captain_send`, agen anggota thread captain | captain saja | sesi Indra untuk arah Kapten; balasan agen token agen anggota |
| `result` | agen pelaksana tugas terkait | task, group, dm | `task_id` wajib, menunjuk tugas yang dikerjakan |
| `verification` | Arlo saja | task, group | `task_id` wajib, putusan verifikasi |
| `announcement` | Indra, Camisado | group, audit | bawaan tidak membangunkan |
| `system` | hub saja | audit, group | tidak bisa dikirim token mana pun dari luar hub |

Checker tidak boleh mengirim kind apa pun. Gateway tidak boleh mengirim
`task`, `result`, `verification`, atau `system`. Telegram cermin tidak
boleh membuat kind apa pun menjadi tugas resmi.
