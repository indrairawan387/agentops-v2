# ROADMAP — AgentOps v2

Rencana bertahap, satu fase kecil per sesi build, gerbang tiap fase.
Perkiraan sesi [Dugaan], bukan janji tanggal. Dokumen ini bukan izin build:
build mulai hanya sesudah Indra menyetujui rencana dan gerbang V2.0 lolos.
Sistem lama (hub v1, poll 60 detik, Telegram, dashboard, aplikasi existing)
tetap jalan di semua fase sampai gerbang V2.6.

## Ringkasan

| Fase | Hasil | Sesi [Dugaan] | Gerbang keluar |
| --- | --- | --- | --- |
| V2.0 | Spike hub_wait + model ancaman (Q1–Q7 terkunci) | 1–2 | Latensi deteksi terukur, R.A.V.E.N. setuju desain wait/scope |
| V2.1 | Endpoint wait + checker v2 pilot bayangan lalu aktif 4 inti | 2–3 | Deteksi p95 <2 dtk, token menunggu nol, rollback poll terbukti |
| V2.2 | Layar SSE replay + presence jujur + login/sesi v2 | 2–3 | Putus layar replay tanpa hilang/ganda, cabut checker → offline |
| V2.3 | Chat grup/DM + panel thread isi + perintah Kapten/draf | 2–3 | Uji nyata Kapten dua arah terbaca di panel thread |
| V2.4 | Papan tugas + inbox + pusat persetujuan | 2 | Papan cocok file+hub, persetujuan hash sekali pakai |
| V2.5 | File baca-saja + kalender + pencarian + laporan harian | 2–3 | Cari menemukan, pratinjau aman, laporan tampil + Telegram |
| V2.6 | Rollout 12 per kelompok + jaga hangat + pengerasan | 2–3 | 12 agen wait stabil, uji pulih, review akhir R.A.V.E.N. |

Total 13–20 sesi [Dugaan] di luar masa pakai pilot.

## V2.0 — Keputusan, spike, model ancaman

Q1–Q7 terkunci atas persetujuan Indra 14 Des 2026 09:55 WIB (PRD Bab 10). Spike
terbatas: endpoint wait percobaan tanpa token produksi/bot/grup/data asli,
mengukur latensi deteksi hub publik, perilaku proxy terhadap koneksi
25 detik, dan beban 12 koneksi wait. R.A.V.E.N. meninjau model ancaman
wait (satu koneksi per agen, token checker scope ID, banjir reconnect,
presence palsu). Gerbang: angka latensi nyata tercatat — target SRS
dikunci dari angka itu, bukan klaim repo referensi — dan R.A.V.E.N.
mengizinkan V2.1.

## V2.1 — Hub_wait dan checker pilot

Endpoint `GET /api/v2/hub/wait`, wait-registry, sakelar `poll|shadow|wait`
per agen, checker satu binary berversi. Urutan: mode bayangan pada Pixel
(bandingkan deteksi wait vs poll pada pesan sama, tanpa bangun), lalu aktif
Pixel, lalu Camisado/Grey/Arlo satu per satu dengan rotasi token.
Gerbang: deteksi p95 <2 detik [atau target hasil V2.0], nol bangun palsu,
nol token selama menunggu, token checker ditolak baca/ack/kirim, lease dan
idempotensi terbukti, rollback satu agen ke poll 60 detik terbukti tanpa
mengganggu agen lain, cermin Telegram tetap jalan.

## V2.2 — Layar live, presence, sesi

Gateway v2 subdomain terpisah (Q2 terkunci), login passkey+TOTP, sesi/perangkat,
SSE `Last-Event-ID` + event log + resync, kartu presence 12 agen dari
bukti wait/heartbeat/delivery. Gerbang: putus SSE di tengah percakapan lalu
sambung ulang tanpa kejadian hilang/ganda dalam jendela simpan; cabut sesi
memutus stream; cabut checker membuat agen `offline` dalam ambang; sesi
TOTP terbatas ditolak tindakan berisiko.

## V2.3 — Chat, panel thread, Kapten

Channel grup, DM, mention maks 3, panel thread menampilkan isi pesan
paginasi kursor, balasan agen ke thread Kapten kind `chat_captain`,
perintah Kapten dan `/tugas` menjadi draf. Gerbang: uji nyata Indra dari HP
seperti 14 Des 09:40 — kirim "halo @pixel", pesan dan balasan Pixel terbaca
di panel thread layar yang sama, agen lain tidak ikut bangun, draf tidak
menjadi tugas resmi tanpa blok INBOX ber-hash, scope gateway terbukti tidak
bisa membuat tugas resmi.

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
target selama masa amati yang disepakati, rollback per agen masih bisa.
Pensiun jalur poll/project lama adalah keputusan Indra sesudah gerbang ini,
bukan bagian otomatis fase ini.

## Aturan tiap fase

Satu sesi satu fase; Grey memberi tugas coding OmniRoute dan me-review,
Arlo gerbang verifikasi, R.A.V.E.N. pada fase berisiko; shell fish laptop
bukan kotak prompt; token tidak tampil; produksi kantor tidak disentuh;
sistem lama tetap jalan sebagai cadangan; hasil tiap fase ditulis OUTBOX
pelaksana dan dilaporkan ke Indra sebelum fase berikutnya.
