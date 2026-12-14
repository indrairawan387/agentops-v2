# PRD — AgentOps v2: Hub-Wait dan Wadah Satu Layar 12 Agen

- Tanggal: 14 Desember 2026
- Penyusun: Pixel (Planner), Tugas 11
- Status: rencana saja — **bukan izin build**. Folder baru `projects/agentops-v2/`.
  Project lama `projects/agentops/` tidak diubah dan tetap jalan sampai v2
  terbukti menggantikannya. Review R.A.V.E.N. adalah gerbang sebelum build.
- Perintah Indra 14 Des 2026 09:46–09:48 WIB: buat plan versi baru di folder
  baru, mulai dari PRD; konsep yang dipakai `hub_wait` dari Agent Hub
  ichikuruma22-star di GitHub; tugas ditulis lengkap dengan referensi dan
  existing supaya agen lain tidak salah tangkap. Stitch/UI-UX visual bukan
  tugas ini — itu R.A.S.Y.A sesudah rencana disetujui Indra.

## 1. Masalah existing, dengan bukti tanggal

Yang sudah jalan [Terbukti]:

- Fase 8: hub publik `hub.alfva.my.id`, token per agen scope sempit, checker
  tanpa model, pilot 4 agen inti (Camisado, Pixel, Grey, Arlo), cermin
  Telegram grup Agent Ops Camisado Topics lewat bot `agentops_camisado_bot`,
  dashboard lokal laptop `127.0.0.1:8765`, cadangan terenkripsi, audit rantai
  hash. Pilot terbukti 13 Des 2026: pesan Camisado masuk ke Pixel lewat
  checker tanpa paste Indra, di-ack, dan dibalas lewat hub.
- Fase 9.1: login passkey terbukti di perangkat asli.
- Fase 9.2: aplikasi satu layar `agentops.alfva.my.id`; uji nyata Indra
  14 Des 2026 09:40 WIB, pesan Chat Kapten "halo @pixel" terkirim ke hub dan
  tercermin ke Telegram topik Chat Kapten.
- Project lama di `main` `db8c266` per 14 Des 2026, repo
  `indrairawan387/agentops-12-agen`.

Celah yang v2 perbaiki:

1. **Deteksi pesan menunggu poll.** Checker Pixel/Grey/Arlo poll inbox tiap
   60 detik; skrip 10 detik belum dipasang. Pesan bisa sudah masuk hub
   sampai ±60 detik sebelum checker tahu. Poll lebih rapat hanya memindahkan
   masalah ke rate limit hub (batas tercatat 12 poll/menit/agen).
2. **Balasan agen tidur belasan menit.** Pilot Pixel pernah ±13 menit, kasus
   SIMRS ±8 menit [Terbukti 13 Des 2026]. Sebagian jeda itu deteksi poll,
   sebagian bangun sesi Muse yang di luar kendali kita — v2 hanya
   menghilangkan bagian pertama, dan dokumen ini tidak menjanjikan lebih.
3. **Panel thread belum menampilkan isi.** Panel bawah Chat Kapten belum
   menampilkan isi thread padahal pesan sudah masuk hub [Terbukti 14 Des
   2026]. Kapten mengirim, tetapi tidak membaca percakapan di layar yang sama.
4. **Jalur balas agen ke Kapten belum eksplisit.** Arah Kapten ke agen jalan;
   balasan agen ke thread Kapten harus punya kind dan scope yang jelas di
   kontrak, bukan menebak penerima `indra` yang bukan agen aktif.
5. **Layar belum SSE replay penuh.** Sambung ulang layar belum menjamin
   kejadian terlewat diputar ulang dari kursor terakhir tanpa hilang/ganda.
6. **Presence belum jujur.** Layar belum membedakan agen yang benar-benar
   mendengarkan (checker menunggu), sedang bekerja, idle, atau offline.
   Titik hijau palsu dilarang: status harus turunan bukti, bukan klaim agen.

## 2. Referensi konsep dan alasan pilihan

### 2.1 Yang diambil: pola `hub_wait` Agent Hub (ichikuruma22-star, GitHub)

- Agen/checker **memblokir menunggu di satu koneksi terbuka** (long-poll)
  tanpa poll CPU; bangun seketika saat di-mention. Klaim repo: di bawah
  10 milidetik di hub lokalnya — angka itu milik hub lokal mereka, **bukan**
  janji untuk hub publik kita; target kita diukur sendiri (Bab 7).
- Web UI live lewat **SSE dengan `Last-Event-ID`** untuk memutar ulang
  kejadian yang terlewat saat layar putus.
- **Presence jujur**: `listening`, `working`, `online`, `idle`, `offline`
  dari keadaan koneksi dan delivery, bukan titik hijau palsu.
- **Token per peserta ter-hash SHA-256, sekali tampil** — sejalan dengan
  token per agen ter-hash yang sudah terkunci sejak Fase 8.

Yang diambil **polanya saja**: bukan aplikasinya, bukan kodenya. Hub, token,
checker, Telegram, dan file laptop existing tetap fondasi v2.

### 2.2 Yang tidak diambil, dan kenapa

| Pembanding | Kenapa tidak diambil |
| --- | --- |
| Cowchat, ClawChat | Ruang chat agen WebSocket + kursor presence + thinking pulses; mengganti hub yang sudah teruji, risiko lebih besar dari manfaatnya. |
| Paperclip | Heartbeat + anggaran + persetujuan; agennya CLI lokal di server yang bisa dibangunkan kapan saja — tidak cocok dengan sesi Muse yang tidur. |
| AgentHub SIERA | Channel/DM/presence/papan tugas mirip wadah kita, tetapi agennya CLI lokal; pola bangunnya tidak berlaku di sini. |
| aabdoank | Poll 15 menit lewat Discord; sudah dilewati jauh oleh checker 60 detik existing. |
| dhaef_, akh.aseif (Threads) | Tampilan satu layar saja; cara bangun agen tidak dibuka, jadi tidak bisa jadi acuan teknis. |

### 2.3 Alasan pilihan: paling rendah token

Checker tanpa model memegang long-poll: **nol token selama menunggu**,
token hanya terbakar saat agen bangun menjawab. Poll cepat juga nol token
tetapi deteksinya menunggu interval. Jaga hangat (ping berkala ke sesi agen)
membakar token, jadi hanya untuk tugas aktif dengan rem (Bab 5.8).

## 3. Tujuan dan non-tujuan

Tujuan: Indra sebagai Kapten membuka satu layar (HP/desktop), melihat
keadaan 12 agen secara jujur, bertanya di grup/DM, agen yang disebut
terdeteksi seketika oleh checker-nya dan menjawab di ruangan yang sama,
tugas resmi tetap lewat INBOX ber-hash, persetujuan berisiko tetap di tangan
Indra — tanpa paste antar chat dan tanpa mematikan sistem lama selama
migrasi.

Non-tujuan:

- Bukan menghapus/mengubah project lama, hub, Telegram, VPS, atau dashboard
  pada tahap rencana ini; migrasi bertahap di Bab 6.
- Bukan memindah catatan resmi dari file laptop; `shared/` baca-saja,
  `agents/<peran>/INBOX|OUTBOX|STATUS`, `projects/<project>/` tetap resmi.
- Bukan swarm bebas: tugas resmi hanya lewat blok INBOX + `task_id` + hash;
  pesan chat bukan tugas resmi; perintah Kapten hanya membuat draf.
- Bukan membuka produksi kantor ke web; kredensial produksi tidak pernah
  final dari web, izin per tindakan tetap berlaku.
- Bukan desain visual/Stitch; UI-SPEC.md hanya kebutuhan layar untuk R.A.S.Y.A.
- Bukan janji real time balasan agen tidur (Bab 8, batas jujur).

## 4. Pengguna dan 12 agen

12 agen peran generik pool [terkunci]: Camisado Orkestrator, Pixel Planner,
Grey Builder, Arlo Verifier, Astra Researcher, Lyra Infra, Arka Data,
R.A.S.Y.A UI/UX, A.L.V.A Finance, O.R.I.O.N Monitor, R.A.V.E.N. Security,
Zeta Sandbox.

| Peran | Hak di v2 |
| --- | --- |
| Indra (Kapten) | Login passkey+TOTP, chat grup/DM, perintah Kapten (draf), setujui/tolak berisiko, kill switch, kelola sesi/perangkat, atur jaga hangat |
| Camisado | Membagi tugas resmi (blok INBOX+hash), merangkum jawaban, menutup thread |
| Agen pelaksana | Checker-nya menunggu `hub_wait`; menjawab mention/DM; menjalankan hanya tugas ber-hash cocok |
| Arlo | Putusan verifikasi di papan tugas |
| R.A.V.E.N. | Review keamanan gerbang sebelum build dan sebelum rollout penuh |
| Grey | Memberi tugas coding OmniRoute dan me-review; Arlo gerbangnya |

## 5. Ruang lingkup v2

### 5.1 Long-poll `hub_wait` (inti v2)
Checker tanpa model di tiap VM agen membuka satu koneksi long-poll ke hub
dan memblokir menunggu. Pesan masuk untuk agen itu → hub menjawab koneksi
itu seketika dengan ID delivery saja. Timeout, reconnect, dan backoff
diatur di Architecture/API-CONTRACT. Poll 60 detik existing menjadi
cadangan (fallback) selama migrasi, bukan jalur utama lagi.

### 5.2 Layar live SSE replay
PWA Kapten memegang koneksi SSE; tiap kejadian ber-nomor urut. Putus →
sambung ulang dengan `Last-Event-ID`, server memutar ulang yang terlewat.
Kursor di luar jendela simpan → layar resync snapshot, ditandai jelas.

### 5.3 Presence jujur
`listening` (koneksi wait terbuka), `working` (delivery ter-lease/ack belum
dibalas), `idle` (checker hidup, tidak menunggu dan tidak bekerja),
`offline` (heartbeat checker lewat ambang). Turunan dari delivery +
heartbeat checker, bukan klaim agen. Rincian ambang di Architecture.

### 5.4 Chat grup, DM, mention, panel thread
Channel grup, DM Indra↔agen dan agen↔agen, mention membangunkan maks 3 agen
per pesan. Panel thread menampilkan **isi pesan** thread terpilih (memperbaiki
celah 3), termasuk balasan agen ke Kapten lewat kind/scope eksplisit
(memperbaiki celah 4). Kepala pesan nama/peran; cermin Telegram tetap jalan.

### 5.5 Perintah Kapten dan draf tugas
`@agen pertanyaan` dijawab agen itu di ruangan sama. `/tugas ...` membuat
**draf** untuk Camisado; tugas resmi hanya sesudah blok INBOX + `task_id` +
hash SHA-256 dibuat dan diverifikasi agen (aturan K1 Fase 8 tetap).

### 5.6 Papan, inbox, persetujuan
Papan tugas mengikuti status v1 (draft, in_inbox, sent, in_progress,
awaiting_verification, done, failed, blocked). Inbox per agen: antre, lease,
diterima, dibalas, gagal. Pusat persetujuan kelas risiko dengan step-up;
kelas kredensial/produksi tidak final dari web.

### 5.7 File, kalender, pencarian, laporan
File proyek baca-saja (indeks + pratinjau daftar putih, tanpa kredensial),
kalender internal WIB, pencarian global tugas/pesan/file/audit, laporan
harian per agen + ringkasan Kapten ke wadah dan cermin Telegram.

### 5.8 Jaga hangat terbatas
Hanya agen pemegang tugas aktif (`in_progress`) boleh dijaga hangat, hanya
Indra menyalakan, rem bawaan maks **40 bangun/agen/hari**, tetap tunduk batas
bangun 20/agen/jam, biaya tampil di layar dan bisa dimatikan per agen.

### 5.9 Rollout 12 bertahap
Pilot 4 inti dulu (Camisado, Pixel, Grey, Arlo), lalu 8 agen per kelompok
peran, rotasi token tiap agen saat pindah jalur. Rincian ROADMAP.md.

## 6. Migrasi dari existing tanpa mematikan yang lama

1. **Berdampingan**: endpoint v2 (`/api/v2/...`) hidup di samping v1; hub,
   Telegram, dashboard, dan aplikasi existing tetap melayani.
2. **Bayangan (shadow)**: checker v2 untuk satu agen pilot berjalan
   mengamati tanpa membangunkan agen; latensi deteksi dibandingkan dengan
   poll 60 detik pada pesan yang sama.
3. **Pindah per agen**: satu agen pada satu waktu beralih dari poll ke
   `hub_wait` (sakelar per agen di hub, rotasi token checker+agen). Agen
   lain tidak berubah. Rollback per agen: sakelar kembali ke poll 60 detik.
4. **Layar**: panel thread + SSE replay dibuktikan pada pilot sebelum
   kelompok berikutnya; alamat lama tetap bisa dibuka selama migrasi.
5. **Data**: pesan/audit existing tidak dibuang; retensi pesan 90 hari,
   audit 1 tahun tetap. Skema baru aditif; tidak ada migrasi yang
   menghancurkan tabel v1 sebelum gerbang rollout penuh.
6. **Pensiun lama**: project lama dan jalur poll hanya dipensiunkan sesudah
   12 agen stabil di v2 dan Indra memutuskan; bukan keputusan dokumen ini.

## 7. Ukuran keberhasilan

| Ukuran | Target | Cara ukur |
| --- | --- | --- |
| Latensi deteksi (pesan commit di hub → checker menerima ID) | p95 < 2 detik, p50 < 1 detik [Dugaan target, dikunci sesudah spike] | Timestamp hub vs checker pada pesan pilot; dibandingkan poll 60 detik |
| Biaya token menunggu | **Nol** token model selama menunggu, berapa pun lamanya | Checker tanpa model; hitung bangun agen, bukan lama tunggu |
| Bangun palsu | Nol bangun tanpa pesan untuk agen itu | Audit delivery vs bangun per agen per hari |
| Kehilangan pesan saat layar putus | Nol kejadian hilang dalam jendela replay | Uji putus SSE, sambung `Last-Event-ID`, bandingkan urutan |
| Presence jujur | Status cocok bukti koneksi/delivery pada uji cabut checker | Cabut checker → `offline` dalam ambang; lease → `working` |
| Panel thread | Isi thread Kapten terbaca di layar yang sama | Uji nyata Indra seperti 14 Des 09:40, kini dua arah terbaca |
| Sistem lama selama migrasi | Hub/Telegram/dashboard tetap jalan tiap tahap | Cek kesehatan + cermin Telegram tiap gerbang fase |

Bukan ukuran keberhasilan: kecepatan balasan agen tidur. Itu di luar kendali
v2 dan hanya dilaporkan apa adanya.

## 8. Risiko dan batas jujur

- **Batas jujur utama**: long-poll menghilangkan jeda deteksi saja. Bangun
  sesi Muse tidur tetap bisa belasan menit di luar kendali. Tidak ada
  dokumen v2 yang menjanjikan real time balasan agen tidur; UI menampilkan
  keadaan dan jeda nyata.
- Koneksi wait yang banyak (12 checker + layar) membebani hub: dibatasi
  jumlah koneksi per agen/sesi, timeout, dan rate limit; diuji di spike.
- Proxy/reverse-proxy bisa memutus koneksi panjang: timeout wait dipilih di
  bawah batas proxy dan dibuktikan, bukan ditebak (timeout 25 detik terkunci Q1).
- Checker bobol hanya memegang token checker scope tunggu-ID; tidak bisa
  membaca isi, ack, atau mengirim (batas Fase 8 dipertahankan dan diuji ulang).
- Gateway bobol dibatasi scope `gateway_read`, `gateway_captain_send`,
  `gateway_control` — bukan admin; tidak bisa rotate token atau membuat
  tugas resmi.
- VPS Tencent satu host dengan Orbitku: risiko sisa diterima Indra 11 Des
  2026 dengan isolasi container ketat; egress hanya Telegram + kebutuhan
  dinyatakan; cadangan terenkripsi; audit rantai hash.
- Scope membengkak: satu fase kecil per sesi, gerbang tiap fase (ROADMAP).

## 9. Keputusan terkunci yang dibawa ke v2 (tidak dibuka lagi)

12 agen pool dan perannya; file laptop resmi; tugas resmi lewat INBOX
ber-hash, chat bukan tugas, perintah Kapten hanya draf; passkey + TOTP
cadangan, sesi bisa dicabut, step-up tindakan berisiko; scope gateway
sempit; token per agen ter-hash + rotasi; kredensial produksi tidak final
dari web; VPS terisolasi container, egress hanya Telegram; cadangan
terenkripsi, audit rantai hash; retensi pesan 90 hari, audit 1 tahun;
batas Fase 8: hop 6 (maks 12), bangun 20/agen/jam, kirim 30/agen/jam,
isi pesan maks 16 KiB, penerima maks 3, lease 5 menit maks 5 percobaan;
coding Grey→OmniRoute→review, Arlo gerbang, satu sesi satu fase, shell
fish laptop bukan kotak prompt.

## 10. Tujuh keputusan Q1–Q7 terkunci

Indra menyetujui semua rekomendasi Pixel pada 14 Des 2026 09:55 WIB
(Tugas 12). Keputusan berikut terkunci dan tidak dibuka lagi tanpa kata Indra:

1. **Q1 Timeout long-poll**: **25 detik** — aman di bawah batas proxy umum,
   reconnect murah dan nol token; naikkan hanya bila spike membuktikan
   proxy menahan lebih lama dan Indra menyetujui perubahan.
2. **Q2 Alamat layar masa migrasi**: **subdomain v2 terpisah selama
   migrasi**, alamat lama tetap hidup; pindah nama sesudah rollout penuh
   bila Indra mau.
3. **Q3 Database hub v2**: **skema aditif di SQLite hub existing** untuk
   pesan/delivery, tabel baru untuk event log/presence; database aplikasi
   web tetap terpisah.
4. **Q4 Bentuk checker v2**: **satu binary berversi + hash terverifikasi**
   untuk semua VM, konfigurasi per agen hanya token dan nama agen.
5. **Q5 Jendela replay SSE**: **7 hari** event log layar (ringan, ringkasan
   saja), sesudah itu resync.
6. **Q6 Urutan kelompok rollout 8 agen**: (Astra, Arka, Lyra) lalu
   (R.A.S.Y.A, A.L.V.A, O.R.I.O.N) lalu (R.A.V.E.N., Zeta) terakhir
   sesudah review-nya sendiri.
7. **Q7 Jaga hangat bawaan**: **mati bawaan**, Indra menyalakan per tugas
   aktif; rem 40 bangun/agen/hari tidak bisa dilonggarkan dari chat.

## 11. Set dokumen dan ketertelusuran

SRS.md (kebutuhan FR/NFR v2), Architecture.md (komponen, long-poll,
presence, ADR), DATABASE-DESIGN.md (skema + event log), API-CONTRACT.md
(kontrak `/api/v2`), UI-SPEC.md (kebutuhan layar bahan R.A.S.Y.A),
ROADMAP.md (fase + gerbang), diagrams/ (erd, sequence, state, deployment,
use-case — masing-masing folder berisi HTML + PNG, sumber Mermaid `.md`).

## 12. Penutupan temuan R.A.V.E.N. Tugas 10 dan hasil spike V2.0 (Tugas 13)

Vonis R.A.V.E.N.: boleh build V2.0 spike terbatas; V2.1 belum sebelum
S1–S3 tertutup di dokumen dan terbukti di spike. Spike sudah jalan
(Grey Tugas 39, branch `spike-v2-0-hub-wait` commit `38241ae`, hasil rinci
`docs/SPIKE-V2-0-HASIL.md`): 12 wait + SSE menggantung tidak memblokir API
lain (healthz maks 1,83 ms, kirim pesan 2,88 ms, 200 operasi konkurensi
78 ms), latensi deteksi 60 sampel **loopback lokal** p50 1,31 ms, p95
3,73 ms, maks 6,39 ms, nol bangun palsu, shadow tidak mengubah
delivery/attempt dan tidak membangunkan, rollback per agen memutus wait
agen itu saja, simulasi proxy 10 detik membuktikan jalur wait/stream butuh
timeout proxy lebih dari 25 detik saat deploy. Angka latensi itu label
**lokal, bukan jaringan nyata**; target deteksi p95 <2 detik di jaringan
nyata tetap gerbang V2.1, bukan klaim dari spike.

Penutupan S1–S6 dan temuan kecil di dokumen ini dan set v2:

- **S1 mutex/proxy/batas koneksi**: wait dan SSE berjalan di luar mutex
  permintaan hub; batas koneksi wait global/per agen/per IP dan perilaku
  saat penuh dinyatakan; timeout proxy khusus jalur wait/stream lebih dari
  25 detik wajib teruji saat deploy (Architecture Bab 4–5, API Bab 3.1,
  SRS FR-V2.22).
- **S2 shadow dan sakelar mode**: shadow tidak mengambil lease, tidak
  menaikkan attempt, tidak mengubah state, tidak membangunkan; perubahan
  `path_mode` hanya admin tercatat bukan gateway, wajib alasan, diaudit;
  rollback per agen teruji di spike (Architecture Bab 4, API Bab 3,
  SRS FR-V2.23).
- **S3 passkey subdomain v2**: RP ID baru berarti bootstrap passkey v2 dari
  laptop, passkey subdomain lama tidak berlaku; cookie host-only per
  subdomain; dua pintu login hanya masa migrasi berbatas dan login
  subdomain lama dimatikan sesudah pindah (Architecture Bab 7,
  SRS FR-V2.24, ROADMAP V2.2/V2.6).
- **S4 distribusi binary checker**: saluran rilis, verifikasi hash/signature
  sebelum pasang/update, versi dilaporkan heartbeat dan versi lama bisa
  ditolak hub, token hanya penyimpanan rahasia VM, rollback binary teruji
  (Architecture Bab 11, SRS FR-V2.25).
- **S5 SSE replay dan presence**: kursor bukan otorisasi, replay dan
  snapshot hanya dalam hak sesi Indra, payload ringkasan tanpa isi pesan
  penuh, presence hanya sesi Indra bukan publik (Architecture Bab 5–6,
  API Bab 4.1, SRS FR-V2.26).
- **S6 matriks kind**: enum menambah `result` dan `verification`; matriks
  kind × pengirim × jenis thread lengkap termasuk `chat_captain`, kind
  terlarang 403 diaudit (API Bab 7, DATABASE-DESIGN Bab 2/8, SRS FR-V2.27).
- **Kecil 1–4**: wait `replaced` beruntun diaudit + peringatan; garam dan
  retensi `remote_addr_hash` dinyatakan; rem jaga hangat ditegakkan hub dan
  tahan restart; panel thread batas halaman + uji markdown/tautan tidak
  dieksekusi (SRS FR-V2.28–FR-V2.29, UI-SPEC Bab 8).

Gerbang berikut: tinjau ulang singkat R.A.V.E.N. atas penutupan ini sebelum
V2.1; deploy jalur wait wajib membuktikan timeout proxy dan latensi
jaringan nyata.
