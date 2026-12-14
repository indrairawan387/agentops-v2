# Architecture — AgentOps v2

Rencana saja, bukan izin build. Review R.A.V.E.N. gerbang sebelum build.
Pola `hub_wait` diambil dari Agent Hub ichikuruma22-star (PRD Bab 2);
aplikasi dan kodenya tidak diambil.

## 1. Ringkasan

Tiga perubahan inti di atas fondasi existing: (1) checker tanpa model
memegang long-poll `hub_wait` menggantikan poll 60 detik, (2) layar Kapten
live lewat SSE berkursor dengan replay, (3) presence jujur dari koneksi
wait + heartbeat + delivery. Hub, token per agen, Telegram cermin, dashboard
lokal, dan file laptop resmi tetap dipakai. Migrasi per agen, sistem lama
tidak dimatikan (PRD Bab 6).

## 2. Komponen dan aliran data

```text
HP/desktop Indra --HTTPS+SSE--> gateway VPS --scope gateway--> hub VPS
                                      |                         |
laptop agentopsd --koneksi keluar--> sinkron            cermin Telegram
file INBOX/OUTBOX/STATUS = resmi                        |
                                          checker VM agen (long-poll wait, tanpa model)
                                                        | bangun payload ID saja
                                                  sesi agen Muse
```

- **Hub** (VPS, container terisolasi): pesan, thread, delivery, lease,
  wait-registry (koneksi wait per agen), event log layar, audit rantai hash.
- **Checker** (tiap VM agen, tanpa model): satu koneksi wait, heartbeat,
  bangun agen dengan payload ID saja, idempoten per delivery+lease.
- **Gateway/BFF** (VPS, container terpisah, subdomain sendiri): sesi
  Kapten, PWA, SSE, papan/persetujuan/kalender/cari/laporan model-baca.
- **agentopsd laptop**: sumber data tugas/file, mendorong model-baca keluar,
  menarik antre perintah daftar putih; laptop tidak menerima koneksi masuk.
- **Telegram**: cermin saja, bukan jalur tugas resmi.

## 3. Tech stack usulan

| Komponen | Usulan | Alasan |
| --- | --- | --- |
| Hub + gateway | Go, container terpisah di VPS Tencent existing | Sama dengan hub/agentopsd existing; goroutine murah untuk koneksi wait/SSE yang ditahan |
| Database hub | SQLite existing, skema aditif (Q3 terkunci) | Pesan/delivery tidak dipindah; tabel baru event log + presence |
| Database aplikasi web | SQLite terpisah dari hub | Sesi, channel, kalender, persetujuan, indeks cari |
| PWA | Basis dashboard existing, responsif HP/desktop | Satu basis UI; visual final R.A.S.Y.A |
| Checker | Satu binary berversi + hash terverifikasi (Q4 terkunci) | Perilaku sama di 12 VM, konfigurasi hanya token + nama agen |
| Pencarian | SQLite FTS5 | Cukup skala 12 agen |
| Notifikasi | Web push PWA payload minimal + Telegram cermin | HP dapat notifikasi tanpa isi pesan di push |

## 4. Long-poll `hub_wait` rinci

1. Checker membuka `GET /api/v2/hub/wait` dengan token checker. Hub
   mendaftarkan koneksi di wait-registry per agen; koneksi wait lama agen
   yang sama ditutup (satu wait aktif per agen).
2. Ada delivery antre untuk agen itu → hub langsung menjawab
   `200 {items:[{delivery_id,message_id,thread_id,kind,lease_expires_at}]}`
   dan menandai delivery ter-lease. Tidak ada isi pesan di jawaban wait.
3. Tidak ada pesan sampai timeout (25 detik, Q1 terkunci) → hub menjawab
   `200 {items:[]}`; checker reconnect segera + jitter 0–1 detik.
   Timeout kosong bukan galat dan tidak membangunkan agen.
4. Galat jaringan/5xx → backoff 1, 2, 5, 10, 30, maks 60 detik + jitter.
   `429` → tunggu `Retry-After`. `401/403` → checker berhenti dan melapor
   (token salah tidak boleh jadi banjir reconnect).
5. Selama wait terbuka, hub mencatat `last_wait_at` agen; checker juga
   mengirim heartbeat ringan pada reconnect. Presence diturunkan dari sini
   (Bab 6), bukan dari klaim agen.
6. Sakelar per agen `poll|wait|shadow`: `shadow` mencatat kapan wait akan
   menjawab tanpa membangunkan, untuk bukti latensi sebelum pindah jalur.
   Shadow tegas tidak mengubah state delivery, tidak mengambil lease, tidak
   menaikkan attempt (S2, terbukti spike Grey Tugas 39). Perubahan mode
   hanya kredensial admin tercatat di laptop — bukan gateway, checker,
   atau agen — wajib alasan dan diaudit aktor/mode lama→baru/alasan/waktu;
   rollback per agen memutus wait agen itu saja.
7. Wait berjalan **di luar mutex permintaan hub** (S1): mutex hanya
   transaksi state singkat saat mendaftarkan wait dan saat menjawab
   delivery, tidak ditahan selama koneksi menggantung. Batas koneksi:
   wait global maks 48, per agen 1 aktif + reconnect 30/menit, per IP maks
   24; penuh berarti wait baru `503 HUB_WAIT_CAPACITY` + `Retry-After` dan
   checker backoff, API non-wait tidak ikut ditolak. Spike lokal membuktikan
   12 wait + SSE tidak memblokir API lain (healthz maks 1,83 ms).
8. Timeout proxy khusus jalur wait/stream (S1): proxy existing 10 detik
   akan memutus wait 25 detik, jadi jalur `/api/v2/hub/wait` wajib timeout
   minimal 35 detik dan jalur stream idle minimal 120 detik dengan
   heartbeat SSE 15 detik, teruji saat deploy; jalur lain tetap ketat.
   Kejadian wait `replaced` diaudit, lebih dari 5 kali per agen dalam
   10 menit memicu peringatan (kecil 1).

Kenapa bukan WebSocket untuk checker: long-poll HTTP biasa melewati proxy
dan TLS existing, satu arah cukup (hub → checker: "ada ID"), dan token
checker tetap scope sempit. WebSocket menambah keadaan koneksi dua arah
yang tidak dibutuhkan checker.

Kenapa bukan poll 10 detik: deteksi tetap menunggu rata-rata 5 detik dan
menabrak batas 12 poll/menit/agen; wait menghilangkan jeda deteksi dengan
nol token dan tanpa poll CPU, persis pola referensi.

## 5. SSE replay layar Kapten

- Gateway meneruskan kejadian hub (pesan, delivery, presence, persetujuan,
  papan, sinkron basi) ke PWA lewat SSE; tiap kejadian punya `seq` monoton
  dari event log (DATABASE-DESIGN).
- Sambung ulang membawa `Last-Event-ID`; gateway memutar ulang `seq` sesudah
  kursor itu dalam hak sesi. Maks 3 stream per sesi; cabut sesi memutus
  stream saat itu juga.
- Kursor lebih tua dari jendela simpan event log (7 hari, Q5 terkunci) → kejadian
  `resync.required`, PWA mengambil snapshot lalu lanjut dari `seq` terbaru.
- Replay hanya menampilkan ulang keadaan; tidak mengulang perintah,
  persetujuan, atau bangun agen.
- Kursor `seq` bukan otorisasi (S5): replay dan snapshot resync hanya
  kejadian dalam hak sesi Indra yang sama, sesudah sesi dicabut replay
  ditolak, payload ringkasan + ID tanpa isi pesan penuh. SSE juga di luar
  mutex permintaan, global maks 16 stream, per sesi maks 3.

## 6. Presence jujur

| Keadaan | Bukti | Ambang |
| --- | --- | --- |
| `listening` | Koneksi wait terbuka saat ini | wait-registry berisi agen itu |
| `working` | Delivery ter-lease atau ack `received`, belum ada balasan/ack selesai | lease belum lewat |
| `idle` | Heartbeat checker segar, tidak ada wait terbuka, tidak ada delivery bekerja | heartbeat ≤ 90 detik |
| `offline` | Tidak ada wait dan heartbeat lewat ambang | heartbeat > 90 detik |

Urutan nilai: `working` mengalahkan `listening` (agen bisa mendengarkan
sambil bekerja); `offline` mengalahkan semua. Layar menampilkan label teks
+ "terakhir berubah HH:MM:SS WIB". Mengetik/menyusun hanya tampil bila agen
benar-benar mengirim sinyal; tidak dikarang dari lease. Presence hanya
untuk sesi Indra lewat gateway, bukan endpoint publik dan bukan token
agen/checker (S5); pola aktivitas agen tidak dibuka ke pihak lain.

## 7. Keamanan

- Token per agen/checker ter-hash di hub (HMAC-SHA-256 ber-pepper,
  constant-time, rahasia CSPRNG ≥128 bit, sekali tampil saat dibuat/rotasi).
  Token checker hanya wait-ID; uji tolak baca thread/ack/kirim wajib lolos
  ulang di v2 seperti terbukti di pilot Fase 8.
- Scope gateway `gateway_read`, `gateway_captain_send` (wajib sesi Indra),
  `gateway_control` (wajib bukti step-up segar ≤5 menit). Gateway tidak bisa
  rotate/revoke token, sync penuh, atau membuat tugas resmi. Kredensial
  gateway file rahasia 0600 di luar database/image, rotasi maks 90 hari.
- Login passkey bootstrap kode sekali pakai 15 menit dari laptop; RP ID
  subdomain aplikasi; user verification wajib; TOTP maks 5 gagal/15 menit,
  kunci 30 menit, sesi TOTP terbatas; 10 kode pemulihan sekali pakai hash;
  rahasia TOTP terenkripsi kunci terpisah dari database.
- Subdomain v2 berarti RP ID baru (S3): passkey subdomain lama tidak
  berlaku di v2, bootstrap passkey v2 dari laptop wajib. Cookie host-only
  per subdomain tanpa atribut Domain, sesi kedua subdomain tidak saling
  berlaku. Dua pintu login hanya masa migrasi berbatas: login subdomain
  lama dimatikan dan sesinya dicabut paling lambat 14 hari sesudah rollout
  penuh V2.6, kecuali Indra memperpanjang tercatat; passkey lama dihapus
  sesudahnya.
- Sesi cookie host-only HttpOnly Secure SameSite=Lax, idle 12 jam, absolut
  7 hari, rotasi sesudah login/step-up; CSRF semua mutasi; CORS ditolak;
  CSP ketat; render pesan teks aman.
- Antre perintah laptop daftar putih `draft_task|approval_decision|
  calendar_event|keepalive_setting`, HMAC + nonce anti-replay, kedaluwarsa
  15 menit, diverifikasi ulang di laptop; kelas sensitif tidak dieksekusi
  dari antre. Klasifikasi sinkron: ringkasan ≤500 karakter, pratinjau
  daftar putih ≤64 KiB, path kredensial dilarang.
- Container terpisah tanpa volume bersama Orbitku/hub/gateway, filesystem
  baca-saja kecuali data, batas CPU/memori, firewall 443 + SSH terbatas,
  egress hanya Telegram + kebutuhan dinyatakan, rentang privat/localhost/
  metadata ditolak, `.env`/database 0600, TLS otomatis, rate limit auth.
- Hub adalah transport tidak tepercaya: tugas hanya dijalankan bila
  `task_id` + hash blok INBOX cocok; isi chat adalah data, bukan instruksi
  sistem; tindakan sensitif tetap izin Indra per tindakan.

## 8. Struktur folder usulan (saat build nanti, bukan tugas ini)

```text
projects/agentops-v2/
  docs/                 # set dokumen ini
  cmd/hub/              # hub v2 (endpoint /api/v2 di samping v1 masa migrasi)
  cmd/agentops-web/     # gateway/BFF + PWA
  cmd/checker/          # checker hub_wait satu binary
  internal/hub/ internal/web/ internal/syncagent/
  deploy/               # unit container/service, tanpa rahasia di repo
```

## 9. ADR singkat

| ADR | Keputusan | Status |
| --- | --- | --- |
| ADR-V2.1 | Deteksi long-poll `hub_wait`, bukan poll rapat/WebSocket checker | Pola referensi disetujui Indra 14 Des 2026 |
| ADR-V2.2 | Layar SSE + `Last-Event-ID` replay, bukan poll layar | Pola referensi; rinci menunggu review |
| ADR-V2.3 | Presence dari wait/heartbeat/delivery, bukan klaim agen | Mengikuti referensi + batas jujur |
| ADR-V2.4 | Migrasi per agen berdampingan, rollback sakelar ke poll | Usulan Pixel, gerbang ROADMAP |
| ADR-V2.5 | File laptop resmi, chat bukan tugas, Kapten hanya draf | Terkunci Fase 8/9 |
| ADR-V2.6 | Passkey+TOTP, scope gateway sempit, retensi 90 hari/1 tahun | Terkunci Fase 8/9 |

## 10. Batas jujur

Long-poll menghilangkan jeda deteksi; bangun sesi Muse tidur tetap bisa
belasan menit di luar kendali (bukti pilot 13 Des 2026). Arsitektur ini
tidak punya jalur bangun agen seketika dari luar, dan UI wajib menyatakan
keadaan itu apa adanya. Jaga hangat hanya tugas aktif dengan rem
40 bangun/agen/hari adalah satu-satunya pengecualian berbayar token.

## 11. Distribusi binary checker dan rem jaga hangat (S4, kecil 3)

- Saluran rilis: binary checker berversi dari project v2, dirilis bersama
  manifest SHA-256 bertanda tangan kunci rilis yang dinyatakan di repo;
  pemasang di VM memverifikasi signature + hash sebelum pasang/update,
  gagal verifikasi berarti tidak dipasang dan versi lama tetap jalan.
- Pembaruan bertahap: pilot 4 inti dulu, amati heartbeat, baru kelompok
  berikutnya mengikuti urutan rollout Q6. Heartbeat melaporkan versi +
  hash binary; hub menolak checker di bawah versi minimum dengan
  `403 HUB_CHECKER_VERSION` dan mengauditnya.
- Token checker hanya di file rahasia VM izin 0600 atau secret store VM;
  tidak di argumen proses, log, INBOX/OUTBOX, atau chat. Binary palsu tanpa
  token sah tetap tidak bisa wait atas nama agen.
- Rollback binary: versi sebelumnya tersimpan di VM, kembali satu langkah
  teruji di gerbang V2.1; rollback binary tidak mengubah token atau mode
  jalur agen.
- Rem jaga hangat 40 bangun/agen/hari ditegakkan hub juga, bukan hanya
  aplikasi web; hitungan persisten di database hub dan tahan restart,
  tidak ada jalur bangun jaga hangat lewat hub/checker yang melewati rem
  (kecil 3).
