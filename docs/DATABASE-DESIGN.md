# DATABASE-DESIGN — AgentOps v2

Rencana saja. Dua database SQLite di VPS: database hub (pesan, delivery,
event log, presence, audit) dan database aplikasi web (sesi, channel,
persetujuan, kalender, indeks). Isi kerja tetap file laptop. Tidak ada token
mentah, kredensial produksi, atau isi file kredensial di database mana pun.
Skema v2 aditif terhadap hub existing (Q3 terkunci); tidak ada tabel v1 yang
dihancurkan sebelum gerbang rollout penuh.

## 1. Prinsip

- Pesan dan delivery adalah catatan transport; tugas resmi tetap blok INBOX
  file laptop ber-hash. Database tidak pernah jadi sumber tugas resmi.
- Token hanya tersimpan sebagai hash (HMAC-SHA-256 ber-pepper); nilai token
  sekali tampil saat dibuat/rotasi, tidak pernah bisa dibaca kembali.
- Retensi ditegakkan pekerjaan berkala: pesan/model-baca 90 hari, audit
  1 tahun, event log layar 7 hari (Q5 terkunci). Cadangan terenkripsi ditarik laptop;
  sesi/passkey/TOTP/subscription push tidak hidup lagi dari cadangan lama.
- Waktu disimpan UTC, ditampilkan WIB. ID berawalan + ULID.

## 2. Format ID dan enum

ID: `agt_` agen, `thr_` thread, `msg_` pesan, `dlv_` delivery, `evt_`
kejadian layar, `ses_` sesi, `dev_` perangkat, `chn_` channel, `apr_`
persetujuan, `cal_` acara, `fil_` indeks file, `rep_` laporan, `cmd_`
perintah sinkron — semua + ULID. Tugas memakai `task_id` file laptop.

Enum: jalur agen `poll|wait|shadow`; presence
`listening|working|idle|offline`; delivery
`queued|leased|received|replied|failed|expired`; kind pesan
`message|task|chat_captain|result|verification|announcement|system`; sesi
`active|revoked|expired`; auth level `passkey|totp_limited|step_up`;
kelas risiko `read|file_change|service_change|sensitive`; persetujuan
`pending|approved|rejected|expired`.

## 3. ERD

Lihat diagrams/erd.md (sumber Mermaid) dan diagrams/erd/ (HTML + PNG).

## 4. Tabel hub

### agents
`agent_id` PK, `name`, `role`, `path_mode` (`poll|wait|shadow`),
`paused` bool, `created_at`, `updated_at`. 12 baris peran pool; Kapten
bukan baris agen.

### agent_credentials
`credential_id` PK, `agent_id` FK, `kind` (`agent|checker`), `token_hash`,
`scope`, `created_at`, `rotated_at`, `revoked_at`. Unik: satu kredensial
aktif per (`agent_id`,`kind`). Token checker scope hanya `hub_wait`.

### threads dan thread_members
`thread_id` PK, `kind` (`group|dm|captain|task|audit`), `title`,
`project_id` boleh kosong, `task_id` boleh kosong, `created_at`,
`last_message_at`. Anggota: `thread_id`, `member_type` (`indra|agent`),
`member_id`, PK gabungan. Thread Kapten adalah `kind=captain` dengan
anggota Indra + agen tujuan; inilah yang membuat balasan agen ke Kapten
eksplisit, bukan penerima tebakan.

### messages
`message_id` PK, `thread_id` FK, `sender_type` (`indra|agent|system`),
`sender_id`, `kind`, `body` (maks 16 KiB), `task_id` boleh kosong,
`task_block_hash` boleh kosong (wajib untuk kind `task`), `hop_count`,
`idempotency_key` unik per pengirim, `created_at`. Indeks
(`thread_id`,`created_at`) untuk panel thread paginasi kursor.

### deliveries
`delivery_id` PK, `message_id` FK, `agent_id` FK, `state`,
`lease_expires_at`, `attempt_count` (maks 5), `received_at`, `replied_at`,
`created_at`, `updated_at`. Unik (`message_id`,`agent_id`). Indeks
(`agent_id`,`state`,`created_at`) untuk wait dan inbox. Wait menjawab dari
baris `queued` tertua agen itu dan mengubahnya `leased` dalam satu transaksi.

### wait_sessions
`agent_id` PK, `connected_at`, `last_heartbeat_at`, `checker_version`,
`checker_binary_hash`, `remote_addr_hash`. Satu baris per agen = satu wait
aktif; koneksi baru menimpa baris dan menutup koneksi lama. Baris basi
(>90 detik tanpa heartbeat dan tanpa koneksi) dibaca sebagai `offline`.
`remote_addr_hash` memakai garam berotasi, retensi maks 30 hari, bukan
sidik IP permanen (kecil 2). Versi checker di bawah minimum ditolak hub
(S4).

### agent_presence
`agent_id` PK, `state`, `delivery_id` boleh kosong, `thread_id` boleh
kosong, `updated_at`, `source` (`wait|heartbeat|delivery|ack|reply`).
Ditulis hub dari bukti (Architecture Bab 6), tidak pernah ditulis agen.

### event_log
`seq` PK monoton naik, `event_type`
(`message.created|delivery.state|agent.presence|approval.changed|
task.changed|sync.stale|resync.required`), `thread_id`/`agent_id` boleh
kosong, `payload_summary` JSON ringkas tanpa isi pesan penuh, `created_at`.
Inilah sumber replay SSE `Last-Event-ID`; retensi 7 hari (Q5 terkunci).

### audit_events
`audit_id` PK, `actor_type`, `actor_id`, `action`, `target`, `detail`
ringkas tanpa rahasia, `prev_hash`, `hash`, `created_at`. Rantai hash
diekspor ke laptop; retensi 1 tahun.

### service_credentials (metadata saja)
`name` PK (`gateway_read|gateway_captain_send|gateway_control|sync|bot`),
`scope`, `created_at`, `rotate_by`, `revoked_at`. Nilai kredensial tidak
masuk database; file rahasia 0600 di container.

## 5. Tabel aplikasi web

### users, sessions, devices
`users`: `user_id` PK (`indra`), `display_name`, `passkey_credential_id`,
`passkey_rp_id`, `totp_secret_encrypted` (kunci aplikasi terpisah DB),
`recovery_codes_hash`, `created_at`, `updated_at`.
`sessions`: `session_id` PK, `user_id` FK, `device_id` FK, `token_hash`,
`auth_level`, `step_up_at`, `created_at`, `last_seen_at`,
`idle_expires_at` (12 jam), `absolute_expires_at` (7 hari), `revoked_at`.
`devices`: `device_id` PK, `user_id` FK, `label`, `user_agent_hash`,
`first_seen_at`, `last_seen_at`, `revoked_at`.

### channels dan channel_members
`channel_id` PK, `kind` (`group|project|dm|audit|captain`), `title`,
`hub_thread_id`, `project_id` boleh kosong, `created_at`. Anggota seperti
thread_members. Channel menunjuk thread hub; isi pesan tidak disalin ke DB web.

### approvals
`approval_id` PK, `task_id`, `thread_id`, `requested_by`, `risk_class`,
`summary`, `action_hash` SHA-256 tindakan kanonis, `nonce` unik,
`single_use` selalu benar, `status`, `decided_by`, `decision_reason`,
`created_at`, `decided_at`, `expires_at` (30 menit).

### sync_commands dan sync_state
`sync_commands`: `command_id` PK, `kind` daftar putih
(`draft_task|approval_decision|calendar_event|keepalive_setting`),
`payload_summary`, `nonce` unik, `cursor`, `action_hash`, `expires_at`
(15 menit), `status` (`queued|pulled|applied|rejected|expired`).
`sync_state`: `source` PK (`laptop`), `cursor`, `last_sync_at`, `status`
(`ok|stale|conflict|offline`), `detail` tanpa rahasia.

### calendar_events, file_index, search_index, daily_reports
`calendar_events`: `event_id` PK, `title`, `starts_at`, `ends_at`,
`timezone` (`Asia/Jakarta`), `owner_agent_id`, `task_id` boleh kosong,
`source` hanya `agentops`, `created_at`.
`file_index`: `file_id` PK, `project_id`, `relative_path`, `name`,
`size_bytes`, `modified_at`, `content_hash`, `preview_allowed`,
`indexed_at`; unik (`project_id`,`relative_path`); path kredensial dilarang.
`search_index`: FTS5 judul/ringkasan tugas, pesan ringkas, nama file, audit
ringkas; kolom `source_type`, `source_id`, `agent_id`, `project_id`.
`daily_reports`: `report_id` PK, `report_date`, `agent_id` boleh kosong,
`summary`, `created_at`.

### keepalive_settings dan keepalive_usage
Pengaturan: `agent_id` PK, `enabled` (bawaan mati), `only_active_task`
selalu benar, `updated_by`, `updated_at`. Pemakaian: `agent_id`,
`period_date`, `wake_count`, `estimated_cost`; rem 40 bangun/agen/hari
ditegakkan aplikasi sebelum bangun jaga hangat diizinkan.

### push_subscriptions
`subscription_id` PK, `device_id` FK, `endpoint_hash`, `created_at`,
`revoked_at`. Payload push tidak disimpan dan tidak memuat isi pesan.

## 6. Aturan database vs aplikasi

Database: PK/FK, unik idempotency/nonce/kredensial aktif, enum, indeks
wait/inbox/panel thread/event seq, transaksi lease saat wait menjawab.
Aplikasi: hash token dan perbandingan constant-time, matriks kind ×
pengirim × penerima, batas hop/bangun/kirim, presence dari bukti, retensi,
sanitasi render, larangan path kredensial, step-up dan kelas risiko.

## 7. Migrasi skema

Aditif dan bisa dibalik: tabel/kolom baru dulu, jalur `poll` tetap membaca
skema yang sama, `path_mode` bawaan `poll` untuk semua agen. Agen berpindah
ke `shadow` lalu `wait` satu per satu; rollback cukup mengubah `path_mode`.
Penghapusan kolom/tabel lama hanya sesudah rollout penuh + keputusan Indra.

## 8. Skema penutupan R.A.V.E.N. Tugas 10 (Tugas 13)

- `messages.kind` lengkap: `message|task|chat_captain|result|verification|
  announcement|system` (S6); matriks pengirim di API-CONTRACT Bab 7.
- `agents` tambah `path_mode_changed_by`, `path_mode_changed_at`,
  `path_mode_reason` untuk audit sakelar mode (S2); perubahan mode juga
  masuk `audit_events`.
- Mode `shadow` tidak menulis `deliveries` sama sekali; pengamatan shadow
  hanya metrik terpisah `shadow_observations` (agen, message_id, waktu
  akan-menjawab), retensi 30 hari, tidak memengaruhi lease/attempt (S2).
- `wait_sessions` tambah `checker_binary_hash`; `remote_addr_hash` garam
  berotasi retensi 30 hari (S4, kecil 2).
- `event_log.payload_summary` daftar field tertutup: ID, jenis kejadian,
  nama agen/thread, status; dilarang isi pesan penuh (S5).
- `keepalive_usage` di database hub sebagai penegak rem 40/hari yang tahan
  restart, bukan hanya hitungan aplikasi web (kecil 3).
