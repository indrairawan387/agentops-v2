# ROADMAP — AgentOps v2

Rencana bertahap, satu fase kecil per sesi build, gerbang tiap fase.
Perkiraan sesi [Dugaan], bukan janji tanggal. Dokumen ini bukan izin build:
build mulai hanya sesudah Indra menyetujui rencana dan gerbang V2.0 lolos.
Sistem lama (hub v1, poll 60 detik, Telegram, dashboard, aplikasi existing)
tetap jalan di semua fase sampai gerbang V2.6.

## Ringkasan

| Fase | Hasil | Sesi [Dugaan] | Gerbang keluar |
| --- | --- | --- | --- |
| V2.0 | Spike hub_wait + model ancaman (Q1–Q7 terkunci) — spike lokal selesai Grey Tugas 39 | 1–2 | Latensi lokal terukur, S1–S6 tertutup dokumen, tinjau ulang R.A.V.E.N. |
| V2.1 | Endpoint wait + checker v2 pilot bayangan lalu aktif 4 inti | 2–3 | Deteksi p95 <2 dtk, token menunggu nol, rollback poll terbukti |
| V2.2 | Layar SSE replay + presence jujur + login/sesi v2 | 2–3 | Putus layar replay tanpa hilang/ganda, cabut checker → offline |
| V2.3 | Chat grup/DM + panel thread isi + perintah Kapten/draf | 2–3 | Uji nyata Kapten dua arah terbaca di panel thread |
| V2.4 | Papan tugas + inbox + pusat persetujuan | 2 | Papan cocok file+hub, persetujuan hash sekali pakai |
| V2.5 | File baca-saja + kalender + pencarian + laporan harian | 2–3 | Cari menemukan, pratinjau aman, laporan tampil + Telegram |
| V2.6 | Rollout 12 per kelompok + jaga hangat + pengerasan | 2–3 | 12 agen wait stabil, uji pulih, review akhir R.A.V.E.N. |

Total 13–20 sesi [Dugaan] di luar masa pakai pilot.

## V2.0 — Keputusan, spike, model ancaman

Q1–Q7 terkunci atas persetujuan Indra 14 Des 2026 09:55 WIB (PRD Bab 10).
R.A.V.E.N. Tugas 10: boleh spike V2.0 terbatas, V2.1 belum sebelum S1–S3
tertutup dokumen dan terbukti spike. Spike selesai Grey Tugas 39 (branch
`spike-v2-0-hub-wait` `38241ae`, `docs/SPIKE-V2-0-HASIL.md`): wait di luar
mutex terbukti, 12 wait + SSE tidak memblokir API lain, latensi deteksi
**loopback lokal** p50 1,31 ms/p95 3,73 ms, shadow tidak ambil
lease/attempt/bangun, rollback per agen, batas koneksi global/per
agen/per IP pulih sesudah lepas, proxy 10 detik membuktikan jalur
wait/stream butuh timeout proxy lebih dari 25 detik saat deploy. Angka
lokal bukan jaringan nyata. Penutupan S1–S6 + kecil 1–4 di dokumen Tugas 13
(PRD Bab 12). Gerbang: tinjau ulang singkat R.A.V.E.N. atas penutupan ini
sebelum V2.1.

## V2.1 — Hub_wait dan checker pilot

Endpoint `GET /api/v2/hub/wait`, wait-registry, sakelar `poll|shadow|wait`
per agen, checker satu binary berversi. Urutan: mode bayangan pada Pixel
(bandingkan deteksi wait vs poll pada pesan sama, tanpa bangun), lalu aktif
Pixel, lalu Camisado/Grey/Arlo satu per satu dengan rotasi token.
Gerbang: S1, S2, S4 tertutup dan terbukti — timeout proxy jalur wait
minimal 35 detik teruji di deploy, latensi deteksi jaringan nyata p95
<2 detik, shadow tidak mengubah state, binary checker terverifikasi
hash/signature + rollback binary teruji; nol bangun palsu, nol token
selama menunggu, token checker ditolak baca/ack/kirim, lease dan
idempotensi terbukti, rollback satu agen ke poll 60 detik tanpa mengganggu
agen lain, cermin Telegram tetap jalan.

## V2.2 — Layar live, presence, sesi

Gateway v2 subdomain terpisah (Q2 terkunci), login passkey+TOTP, sesi/perangkat,
SSE `Last-Event-ID` + event log + resync, kartu presence 12 agen dari
bukti wait/heartbeat/delivery. Gerbang: S3 dan S5 tertutup — bootstrap passkey subdomain v2 dari laptop,
cookie host-only per subdomain, rencana mematikan login lama tercatat;
putus SSE di tengah percakapan lalu sambung ulang tanpa kejadian
hilang/ganda dalam jendela simpan, replay sesudah cabut sesi ditolak,
payload ringkasan saja, presence hanya sesi Indra; cabut checker membuat
agen `offline` dalam ambang; sesi TOTP terbatas ditolak tindakan berisiko.

## V2.3 — Chat, panel thread, Kapten

Channel grup, DM, mention maks 3, panel thread menampilkan isi pesan
paginasi kursor, balasan agen ke thread Kapten kind `chat_captain`,
perintah Kapten dan `/tugas` menjadi draf. Gerbang: uji nyata Indra dari HP
seperti 14 Des 09:40 — kirim "halo @pixel", pesan dan balasan Pixel terbaca
di panel thread layar yang sama, agen lain tidak ikut bangun, draf tidak
menjadi tugas resmi tanpa blok INBOX ber-hash, scope gateway terbukti tidak
bisa membuat tugas resmi. S6 tertutup: matriks kind lengkap termasuk
`result`/`verification`/`chat_captain` teruji kind terlarang 403 diaudit;
panel thread maks 50 pesan per halaman, markdown/tautan tidak dieksekusi.

## V2.4 — Papan, inbox, persetujuan

Sinkron model-baca laptop, papan status v1, inbox delivery per agen
termasuk jalur poll/shadow/wait, pusat persetujuan kelas risiko terikat
hash sekali pakai kedaluwarsa 30 menit, kill switch step-up. Gerbang: tidak
ada tugas ganda/hilang terhadap file+hub; kelas sensitif ditolak web
terbukti uji; antre perintah laptop di luar daftar putih ditolak dan diaudit.

## V2.5 — File, kalender, cari, laporan

Indeks file tanpa kredensial + pratinjau daftar putih, kalender internal
WIB, pencarian FTS5, laporan harian ke wadah + cermin Telegram. Gerbang:
cari menemukan tugas/pesan/file yang benar, pratinjau HTML/SVG tidak
dieksekusi, symlink keluar root ditolak, laporan ringkasan saja.

## V2.6 — Rollout 12 dan pengerasan

Delapan agen tersisa per kelompok peran urutan Q6 terkunci satu per satu: bayangan,
aktif wait, rotasi token, amati. Jaga hangat hanya tugas aktif, bawaan
mati (Q7 terkunci), rem 40 bangun/agen/hari, biaya tampil. Cadangan diuji pulih,
audit diekspor rantai hash, panduan pakai Kapten, review akhir R.A.V.E.N.
Gerbang: 12 agen `listening` stabil, latensi deteksi dan bangun palsu dalam
target selama masa amati yang disepakati, rollback per agen masih bisa,
login subdomain lama dimatikan dan sesinya dicabut paling lambat 14 hari
sesudah rollout penuh kecuali Indra memperpanjang tercatat (S3).
Pensiun jalur poll/project lama adalah keputusan Indra sesudah gerbang ini,
bukan bagian otomatis fase ini.

## Aturan tiap fase

Satu sesi satu fase; Grey memberi tugas coding OmniRoute dan me-review,
Arlo gerbang verifikasi, R.A.V.E.N. pada fase berisiko; shell fish laptop
bukan kotak prompt; token tidak tampil; produksi kantor tidak disentuh;
sistem lama tetap jalan sebagai cadangan; hasil tiap fase ditulis OUTBOX
pelaksana dan dilaporkan ke Indra sebelum fase berikutnya.
