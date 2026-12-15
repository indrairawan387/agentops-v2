# AUDIT VISUAL — Stitch/DESIGN lawan UI live AgentOps v2

- Tanggal: 15 Desember 2026 · Penyusun: R.A.S.Y.A (UI/UX Designer), Tugas 7
- Konteks: Arlo Tugas 40 "visual Stitch belum sama" (sedang, celah visual bukan fungsi); R.A.V.E.N. Tugas 19 vonis pakai penuh 12 agen. Audit ini desain/dokumen saja — tidak ada build/deploy, hub/Telegram/VPS/produksi tidak diubah.
- Sumber lawan: Stitch "AgentOps v2" (7 layar, projects/11558641905111111672) + `DESIGN.md` + `Design-System.md` + `mockup-v2.html` (V-01–V-12 + HP-1..3) lawan UI live `agentops-v2.alfva.my.id` desktop 1920×1077 (sesi Indra di Chrome laptop, screenshot 15 Des 2026) + CSS live untuk HP (iframe HP ditolak X-Frame-Options, jadi HP dinilai dari media query + struktur, bukan screenshot perangkat).
- Yang mengikat tetap DESIGN/Design-System/mockup; contoh data Stitch boleh bergeser.

## Yang sudah sama [Terbukti]

- Token warna live = mockup persis (bg #050B14, panel #0A1524, cyan #19D3E6, success/warning/danger/violet/blue/pink sama), Inter + JetBrains Mono, radius panel 10px/kartu 8px/badge 999px. Fondasi visual tidak perlu diganti.
- Panel thread berisi isi pesan sudah ada di live (celah 14 Des tertutup), banner basi SSE + "Basi sejak HH:MM:SS" tampil, presence label Indonesia (Mendengarkan/Bekerja/Idle/Offline), komposer Kapten `@agen atau /tugas`, panel File/Kalender/Cari/Laporan/Rollout/Warm/Backup/Audit semua ada.

## Daftar beda, urut prioritas

### P0 — struktur layar
1. **Satu halaman scroll raksasa vs layar per tugas.** Live: 14 section ditumpuk satu halaman, tinggi scroll ±8.379px di desktop; navigasi berupa pill anchor di kepala. Desain: wadah satu layar dengan sidebar 238px dan tampilan berganti per menu (V-02 Chat, V-04 Status Agen, V-05 Papan, V-07 Persetujuan, dst), chat+thread+agen terlihat bersama tanpa scroll halaman. Ini beda terbesar yang dirasakan.
2. **Presence tampil ganda.** Live: daftar agen di kolom kiri DAN kartu agen di kolom kanan, isi sama. Desain: satu panel agen kanan (bisa dilipat); kolom kiri untuk channel/DM. Akibat live: kolom kiri sempit, label presence membungkus ke baris baru, nama+peran bertabrakan.
3. **Label basi sesudah rollout tuntas.** Live masih menulis "Agen Pilot (4 inti) — Presence Jujur", "label rollout jujur: 4 inti aktif, 8 menunggu rollout nyata", DM hanya 4 inti (Arlo/Grey/Pixel/Camisado), dan di Pengaturan R.A.V.E.N./Zeta tampil mode `poll` padahal 12/12 sudah wait. Desain + keadaan nyata: 12 agen wait, DM 12 agen.
4. **HP belum jadi bentuk HP.** Live hanya punya media query 1100px (kolom jadi satu) dan 900px (grid panel satu kolom): tidak ada navigasi bawah Chat·Tugas·Setujui(badge)·Cari·Lainnya, tidak ada panel thread layar penuh/lembar agen, target sentuh ≥44px belum dijamin. Desain HP-1..3 belum terwujud; di HP live = halaman desktop yang menumpuk sangat panjang.

### P1 — komponen inti
5. **Kartu agen.** Stitch/mockup V-04: avatar 2 huruf beraksen per agen, badge presence Indonesia + enum mono (`Mendengarkan · listening`), tugas/keadaan terakhir, jam terakhir berubah, antrean, jalur poll/shadow/wait. Live: avatar 1 huruf (A bertabrakan untuk A.L.V.A/Arka/Arlo/Astra), badge Indonesia saja tanpa enum, teks checker berulang sama di semua kartu, tanpa antrean/terakhir berubah.
6. **Pesan di panel thread.** Desain: kepala `Nama • Peran` + jam mono WIB, status delivery per pesan (antre/lease/diterima/dibalas), aksen amber hanya Kapten, kepadatan nyaman. Live: kepala username kecil (`indra`, `arlo`) tanpa peran, tanpa status delivery per pesan, garis aksen amber di semua pesan, kartu pesan sangat tinggi/kosong untuk pesan satu baris.
7. **Papan tugas.** Desain V-05: kolom status (Draf/Inbox/Terkirim/Berjalan/Menunggu/Selesai/Terhambat) dengan kartu agen/project/thread. Live: "Papan Tugas & Draf" berupa daftar draf + ringkasan thread, belum papan kolom.
8. **Persetujuan.** Desain V-07: kelas risiko sebelum tombol, hash ringkas, kedaluwarsa 30 menit, tolak beralasan, step-up, riwayat; sensitif tanpa setujui final di web. Live: formulir "Buat Persetujuan" tampil setara daftar; hierarki risiko/kedaluwarsa belum jadi pusat layar.
9. **Grid panel bawah boros ruang.** Live panel File/Kalender/Cari/Laporan dalam grid 4 kolom dengan kolom kosong sangat tinggi (section tak sama tinggi), Pengaturan agen terjepit kolom kanan sempit dengan teks membungkus. Desain: tiap layar memakai lebar penuh ruangannya.

### P2 — poles
10. Kepala layar live berupa judul besar + pill; desain: kepala ringkas `KAPTEN: INDRA · 12 AGEN` + indikator `Live · SSE` selalu terlihat. Grid latar tipis desain belum terasa di live. Chip mention + peringatan presence saat mengetik `@` (desain §5) belum terlihat. Meter jaga hangat angka/40 + persen (keputusan visual 5) belum jadi tampilan utama panel Warm.

## Spesifikasi samakan untuk Grey (tanpa mengubah fungsi/API)

Urutan aman, tiap langkah bisa diverifikasi Arlo lawan mockup:

1. **Kerangka**: sidebar kiri 238px (logo AgentOps v2, menu Chat Kapten/Status Agen/Papan Tugas/Inbox/Persetujuan/File/Kalender/Cari/Laporan/Pengaturan, indikator Live·SSE + sesi di bawah); klik menu mengganti tampilan (section lain `hidden`), bukan anchor scroll. Kepala ringkas, banner basi tetap.
2. **Chat (V-02)**: tiga kolom — channel+DM 12 agen (238px) | chat Kapten + komposer menempel bawah | panel thread berisi pesan + panel agen kanan bisa dilipat (keadaan diingat per perangkat). Hapus presence ganda di kiri.
3. **Kartu agen (V-04)**: avatar 2 huruf aksen per agen (peta aksen menunggu keputusan Indra, lihat preview), badge `Indonesia · enum`, baris keadaan, mono `HH:MM:SS WIB · Antrean: n · Jalur: wait`. Judul "Status 12 Agen", hapus label pilot/4 inti.
4. **Pesan**: kepala `Nama • Peran`, jam mono, chip status delivery per pesan, amber hanya Kapten, padding kartu rapat (nyaman bawaan).
5. **Papan (V-05)**: kolom status horizontal scroll, kartu ringkas; draf berlabel putus-putus.
6. **Persetujuan (V-07)**: daftar kartu risiko dulu (kelas, hash ringkas, sisa kedaluwarsa), tombol Setujui (step-up)/Tolak beralasan; formulir buat di bawah/lipat.
7. **HP (≤900px)**: navigasi bawah tetap Chat·Tugas·Setujui(badge jumlah)·Cari·Lainnya, target ≥44px, panel thread layar penuh saat thread dibuka, panel agen jadi lembar geser; komposer menempel di atas nav bawah.
8. **Label jujur mutakhir**: 12 agen wait di semua label; mode per agen dibaca dari data nyata, bukan teks statis.
9. Token/font/radius tidak diubah (sudah sama). Tidak ada kolom rahasia, status selalu teks+warna, fokus cincin cyan, gerak dikurangi dihormati.

## Keputusan visual yang menunggu Indra [Dugaan — rekomendasi]

Lihat preview `preview-keputusan-visual.png`:
- **A (rekomendasi)**: samakan penuh bertahap sesuai spesifikasi di atas (kerangka+chat dulu, lalu papan/persetujuan/HP). Ini menutup temuan Arlo40.
- **B**: poles ringan saja (label basi, presence ganda, kartu agen, pesan) tanpa mengubah kerangka scroll. Lebih cepat, tetapi beda P0-1 dan HP tetap terbuka.
- Peta aksen per agen tetap satu keputusan bersama Fase 8/9/v2 (varian A apa adanya vs B 12 unik, preview 14 Des) — spesifikasi kartu agen di atas jalan dengan keduanya.
- Kepadatan chat nyaman bawaan; panel thread tetap terlihat bersama chat (rekomendasi DESIGN §7.3–7.4) dianggap dipakai kecuali Indra mengubah.

Persetujuan preview/audit ini bukan izin build/deploy; pembangunan oleh Grey menunggu perintah tersendiri.
