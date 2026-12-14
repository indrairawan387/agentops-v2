# SRS — AgentOps v2 (Hub-Wait, Satu Layar 12 Agen)

Kebutuhan fungsional/non-fungsional, antarmuka, dan matriks ketertelusuran.
Rencana saja, bukan izin build. Acuan: PRD.md Tugas 11; keputusan terkunci
Fase 8/9 dibawa utuh (PRD Bab 9).

## 1. Pendahuluan

v2 mengganti deteksi poll 60 detik dengan long-poll `hub_wait` pada checker
tanpa model, menambah SSE replay berkursor dan presence jujur di layar
Kapten, dan memperbaiki panel thread serta jalur balas agen ke Kapten.
Sistem lama tetap jalan selama migrasi per agen (PRD Bab 6). File laptop
tetap catatan resmi; hub tetap transport tidak tepercaya untuk keaslian
instruksi; web adalah permukaan Indra.

## 2. Kebutuhan fungsional — deteksi dan delivery

- **FR-V2.01** Checker tiap agen memegang satu koneksi long-poll
  `GET /api/v2/hub/wait` dengan token checker scope tunggu; hub menahan
  jawaban sampai ada delivery untuk agen itu atau timeout tercapai.
- **FR-V2.02** Jawaban wait hanya berisi ID (delivery, message, thread,
  kind, lease) — tidak ada isi pesan. Checker membangunkan agen hanya bila
  ada ID; timeout kosong tidak membangunkan siapa pun.
- **FR-V2.03** Timeout wait **25 detik** (Q1 terkunci Indra 14 Des 2026); checker
  reconnect segera dengan jitter 0–1 detik. Galat jaringan/5xx: backoff
  1, 2, 5, 10, 30, maks 60 detik + jitter. HTTP 429: hormati `Retry-After`.
- **FR-V2.04** Satu koneksi wait aktif per agen; koneksi baru menggantikan
  yang lama (yang lama ditutup hub dengan kode jelas), mencegah bangun ganda.
- **FR-V2.05** Delivery memakai lease 5 menit, maks 5 percobaan, antre ulang
  sesudah lease lewat; ack `received` dan ack balasan terpisah.
- **FR-V2.06** Idempotensi: bangun idempoten per `delivery_id` + lease;
  kirim pesan idempoten per `Idempotency-Key`; replay SSE tidak mengulang
  perintah/persetujuan.
- **FR-V2.07** Sakelar jalur per agen di hub: `poll` (lama) atau `wait`
  (v2); rollback per agen tanpa mengubah agen lain. Mode bayangan mengamati
  tanpa membangunkan untuk perbandingan latensi.
- **FR-V2.08** Batas Fase 8 tetap: hop 6 (maks 12), bangun 20/agen/jam
  dengan penggabungan antrean, kirim 30/agen/jam dan 5/menit, isi pesan
  maks 16 KiB, penerima maks 3 agen per pesan, announcement semua hanya
  Indra/Camisado dan bawaan tidak membangunkan.

## 3. Kebutuhan fungsional — layar Kapten

- **FR-V2.09** Login passkey utama + TOTP cadangan; sesi perangkat
  terdaftar, bisa dicabut, idle 12 jam, absolut 7 hari, step-up segar
  5 menit untuk tindakan berisiko; sesi TOTP terbatas (PRD/Architecture).
- **FR-V2.10** Layar live SSE `GET /api/v2/web/events/stream` dengan
  `Last-Event-ID`; kejadian terlewat diputar ulang berurutan; kursor di
  luar jendela simpan memicu resync snapshot bertanda jelas; putus koneksi
  menampilkan tanda basi.
- **FR-V2.11** Presence per agen: `listening|working|idle|offline`
  diturunkan dari koneksi wait, heartbeat checker, dan delivery; label teks
  + waktu terakhir berubah; tidak ada status karangan agen.
- **FR-V2.12** Chat grup channel + DM Indra↔agen dan agen↔agen; mention
  maks 3 membangunkan agen tujuan; kepala pesan nama/peran; cermin Telegram
  tetap menerima salinan.
- **FR-V2.13** Panel thread menampilkan isi pesan thread terpilih
  (pengirim, waktu WIB, isi teks aman, status delivery), paginasi kursor,
  dan berubah live lewat SSE tanpa refresh.
- **FR-V2.14** Balasan agen ke thread Kapten memakai kind dan scope
  eksplisit di kontrak API; agen tidak perlu — dan tidak boleh — menebak
  penerima manusia sebagai agen.
- **FR-V2.15** Perintah Kapten: `@agen` dijawab di ruangan sama; `@semua`
  hanya Indra/Camisado, jawaban dirangkum Camisado; `/tugas` membuat draf,
  bukan tugas resmi; hash blok INBOX tetap gerbang agen.
- **FR-V2.16** Papan tugas status v1 + inbox per agen (antre, lease,
  diterima, dibalas, gagal) cocok dengan file laptop dan hub.
- **FR-V2.17** Pusat persetujuan kelas risiko `read|file_change|
  service_change|sensitive`; terikat hash tindakan, sekali pakai,
  kedaluwarsa 30 menit; `sensitive` ditolak final dari web.
- **FR-V2.18** File proyek baca-saja: indeks, pratinjau daftar putih
  maks 64 KiB, ringkasan sinkron maks 500 karakter, path kredensial dilarang.
- **FR-V2.19** Kalender internal WIB, pencarian global
  tugas/pesan/file/audit, laporan harian per agen + ringkasan Kapten ke
  wadah dan cermin Telegram.
- **FR-V2.20** Jaga hangat hanya tugas aktif, hanya Indra menyalakan, rem
  maks 40 bangun/agen/hari, biaya tampil; kill switch agen/thread dengan
  konfirmasi dua langkah + step-up.
- **FR-V2.21** Rollout bertahap: pilot 4 inti, lalu 8 agen per kelompok
  peran (urutan Q6 terkunci PRD Bab 10), rotasi token checker+agen tiap pindah jalur.

## 4. Kebutuhan non-fungsional

- **NFR-V2.01 Latensi deteksi** p95 < 2 detik, p50 < 1 detik dari commit
  pesan di hub sampai checker menerima ID [Dugaan target; dikunci sesudah
  spike fase V2.0 mengukur hub publik nyata].
- **NFR-V2.02 Token menunggu nol**: checker tanpa model; lama menunggu
  tidak membakar token berapa pun; yang dihitung dan dibatasi adalah bangun.
- **NFR-V2.03 Keamanan internet**: TLS otomatis, HSTS, CSP, CSRF semua
  mutasi, CORS ditolak, cookie host-only HttpOnly Secure SameSite=Lax,
  rate limit login/auth gagal 10/menit/IP, audit rantai hash.
- **NFR-V2.04 Scope sempit**: token checker hanya wait-ID; token agen hanya
  thread-nya; gateway hanya `gateway_read|gateway_captain_send|
  gateway_control`; tidak ada token yang bisa rotate token lain atau
  membuat tugas resmi kecuali jalur resmi Camisado/Indra.
- **NFR-V2.05 Ketersediaan**: web/gateway mati tidak menghentikan hub,
  checker, Telegram, dashboard lokal; hub mati membuat checker backoff,
  bukan banjir reconnect; layar basi bertanda, bukan diam membeku.
- **NFR-V2.06 Kapasitas koneksi**: 12 wait checker + maks 3 stream
  SSE/sesi Kapten ditahan hub/gateway tanpa thread per koneksi yang boros;
  batas konkurensi dan timeout dinyatakan dan diuji beban ringan.
- **NFR-V2.07 Data**: retensi pesan 90 hari, audit 1 tahun, event log layar
  7 hari (Q5 terkunci); cadangan terenkripsi, uji pulih sebelum rollout penuh;
  sesi/passkey/TOTP tidak hidup lagi dari cadangan lama.
- **NFR-V2.08 Aksesibilitas**: status tidak hanya warna, target sentuh HP
  ≥44px, fokus keyboard terlihat, hormati gerak dikurangi.
- **NFR-V2.09 Kejujuran latensi UI**: layar menampilkan keadaan agen dan
  jeda nyata; tidak ada tulisan yang menjanjikan balasan agen tidur seketika.

## 5. Antarmuka

Checker ↔ hub `/api/v2/hub/wait` + inbox/ack v1 yang dipertahankan;
agen ↔ hub kirim/baca thread token agen; PWA ↔ gateway BFF sesi + SSE;
gateway ↔ hub scope gateway; laptop `agentopsd` ↔ gateway sinkron keluar
(model-baca + antre perintah daftar putih HMAC nonce, kedaluwarsa 15 menit);
hub → Telegram cermin. Kontrak rinci API-CONTRACT.md.

## 6. Matriks ketertelusuran

| Kebutuhan | Dokumen rinci | Fase ROADMAP | Uji gerbang |
| --- | --- | --- | --- |
| FR-V2.01–04, NFR-V2.01/02/06 | Architecture, API-CONTRACT | V2.0 spike, V2.1 | latensi deteksi vs poll, timeout/reconnect, token nol |
| FR-V2.05–08 | DATABASE-DESIGN, API-CONTRACT | V2.1 | lease/idempotensi, sakelar rollback, batas hop/bangun |
| FR-V2.09, NFR-V2.03/04 | Architecture, API-CONTRACT | V2.2 | login gagal beruntun, cabut sesi memutus stream, scope ditolak |
| FR-V2.10–11 | Architecture, DATABASE-DESIGN | V2.2 | putus SSE replay tanpa hilang/ganda, cabut checker → offline |
| FR-V2.12–15 | UI-SPEC, API-CONTRACT | V2.3 | Kapten bertanya, agen menjawab terbaca di panel thread |
| FR-V2.16–17 | DATABASE-DESIGN, UI-SPEC | V2.4 | papan cocok file+hub, persetujuan hash sekali pakai |
| FR-V2.18–19 | DATABASE-DESIGN, UI-SPEC | V2.5 | cari menemukan, pratinjau aman, laporan harian |
| FR-V2.20–21, NFR-V2.07 | ROADMAP | V2.6 | rem jaga hangat, rollout 12, uji pulih, review R.A.V.E.N. |

## 7. Di luar lingkup SRS ini

Desain visual/Stitch (R.A.S.Y.A), kode build, perubahan project lama,
produksi kantor, aplikasi native HP, multi-pengguna publik.

## 8. Kebutuhan penutupan R.A.V.E.N. Tugas 10 (Tugas 13)

- **FR-V2.22 (S1)** Wait dan SSE berjalan di luar mutex permintaan hub;
  mutex hanya transaksi state singkat. Batas koneksi: wait global maks 48,
  per agen 1 aktif + reconnect 30/menit, per IP maks 24; SSE global maks
  16, per sesi maks 3. Penuh: wait baru `503 HUB_WAIT_CAPACITY` +
  `Retry-After`, checker backoff, API non-wait tidak ikut ditolak. Proxy
  jalur wait/stream timeout lebih dari 25 detik (wait minimal 35 detik,
  stream idle minimal 120 detik + heartbeat SSE 15 detik); jalur lain
  tetap ketat. Terbukti spike lokal Grey Tugas 39; teruji ulang saat deploy.
- **FR-V2.23 (S2)** Mode `shadow` tidak mengubah state delivery, tidak
  mengambil lease, tidak menaikkan attempt, tidak membangunkan; hanya
  mencatat metrik kapan wait akan menjawab. Perubahan `path_mode` hanya
  kredensial admin tercatat di laptop, bukan gateway/checker/agen, wajib
  alasan, diaudit (aktor, mode lama→baru, alasan, waktu). Rollback per
  agen memutus wait agen itu saja.
- **FR-V2.24 (S3)** Subdomain v2 = RP ID passkey baru: bootstrap passkey v2
  kode sekali pakai 15 menit dari laptop, passkey subdomain lama tidak
  berlaku di v2. Cookie host-only per subdomain tanpa atribut Domain. Dua
  pintu login hanya masa migrasi; login subdomain lama dimatikan dan
  sesinya dicabut paling lambat 14 hari sesudah rollout penuh V2.6, kecuali
  Indra memperpanjang tercatat.
- **FR-V2.25 (S4)** Binary checker dari saluran rilis berversi project v2;
  manifest SHA-256 bertanda tangan diverifikasi sebelum pasang/update,
  gagal verifikasi = tidak dipasang. Heartbeat melaporkan versi + hash
  binary; hub menolak versi di bawah minimum `403 HUB_CHECKER_VERSION`.
  Token checker hanya file rahasia VM izin 0600 atau secret store VM,
  tidak di argumen proses/log. Rollback ke binary versi sebelumnya teruji.
- **FR-V2.26 (S5)** Kursor SSE `seq` bukan otorisasi: replay dan snapshot
  resync hanya kejadian dalam hak sesi Indra yang sama; sesudah sesi
  dicabut replay ditolak. Payload event ringkasan + ID saja, tanpa isi
  pesan penuh. Endpoint presence hanya untuk sesi Indra lewat gateway,
  bukan publik dan bukan token agen/checker.
- **FR-V2.27 (S6)** Kind lengkap `message|task|chat_captain|result|
  verification|announcement|system` dengan matriks kind × pengirim ×
  jenis thread di API-CONTRACT Bab 7; `result` dari agen pelaksana,
  `verification` hanya Arlo, kind terlarang `403 HUB_FORBIDDEN_SCOPE`
  diaudit.
- **FR-V2.28 (kecil 1–2)** Kejadian wait `replaced` diaudit; lebih dari
  5 kali per agen dalam 10 menit memicu peringatan ke Kapten/Camisado.
  `remote_addr_hash` memakai garam berotasi dan retensi maks 30 hari,
  bukan sidik IP permanen.
- **FR-V2.29 (kecil 3–4)** Rem jaga hangat 40 bangun/agen/hari ditegakkan
  hub juga, bukan hanya aplikasi web; hitungan persisten di database dan
  tahan restart; tidak ada jalur bangun jaga hangat lewat hub/checker yang
  melewati rem. Panel thread maks 50 pesan per halaman kursor; markdown
  dan tautan tidak dieksekusi, diuji di gerbang V2.3.
- **NFR-V2.10 Spike V2.0 tercatat jujur**: latensi loopback lokal p50
  1,31 ms/p95 3,73 ms (Grey Tugas 39, `38241ae`) bukan angka jaringan
  nyata; target p95 <2 detik jaringan nyata tetap gerbang V2.1.
