# UI-SPEC — AgentOps v2 Satu Layar

Rencana saja. Dokumen ini mengunci layar dan perilaku sebagai bahan
R.A.S.Y.A; desain visual, Stitch, dan gaya final bukan tugas ini dan
menunggu rencana disetujui Indra.

## 1. Prinsip

- Satu wadah Kapten: keadaan 12 agen terbaca satu layar, perintah di chat,
  jawaban terbaca di ruangan yang sama — termasuk panel thread berisi isi
  pesan, celah existing 14 Des 2026 yang wajib tertutup di v2.
- Jujur soal keadaan: presence dari bukti, tanda basi saat putus, jeda
  bangun agen dinyatakan apa adanya. Tidak ada titik hijau palsu dan tidak
  ada tulisan yang menjanjikan balasan agen tidur seketika.
- HP satu kolom navigasi bawah; desktop multi-panel. Status tidak hanya
  warna: label teks selalu ada.

## 2. Tata letak

Desktop:

```text
+------------+-------------------------------+------------------+
| Channel/DM | Chat grup / DM                | 12 agen presence |
| Papan      | panel thread: isi pesan       | tugas berjalan   |
| Inbox      | kotak perintah Kapten         | persetujuan      |
| File       |                               |                  |
| Kalender   |                               |                  |
| Cari       |                               |                  |
+------------+-------------------------------+------------------+
```

HP: navigasi bawah Chat, Tugas, Setujui, Cari, Lainnya. Panel agen jadi
lembar geser; panel thread layar penuh saat thread dibuka; tombol
persetujuan besar (target sentuh ≥44px); PWA bisa dipasang di layar utama.

## 3. Layar dan isi wajib

| Layar | Isi wajib |
| --- | --- |
| Login | Passkey, cadangan TOTP, pesan gagal tidak membocorkan sebab, bedakan sesi passkey vs TOTP terbatas |
| Chat grup | Channel, kepala nama/peran, mention maks 3, perintah Kapten, status delivery tiap pesan |
| Panel thread | **Isi pesan** thread terpilih: pengirim/peran, waktu WIB, isi teks aman, status antre/lease/diterima/dibalas, paginasi kursor ke pesan lama, berubah live via SSE |
| DM agen | Thread Indra↔agen (kind captain), presence agen itu, tugas terkait, balasan agen terbaca di tempat sama |
| Kartu agen | 12 agen: nama, peran, presence `listening/working/idle/offline` label teks, terakhir berubah, antre, tugas aktif |
| Papan tugas | Kolom status v1, kartu agen/project/thread/verifikasi Arlo, filter agen/project |
| Inbox agen | Antre, lease + sisa waktu, diterima, dibalas, gagal; jalur `poll/shadow/wait` agen itu |
| Pusat persetujuan | Ringkasan risiko, hash tindakan ringkas, kedaluwarsa 30 menit, setujui/tolak beralasan, step-up, riwayat |
| File proyek | Pohon project, pratinjau baca-saja, tanda basi sinkron laptop |
| Kalender | Hari/minggu/bulan WIB, acara tugas/laporan/tenggat |
| Pencarian | Global tugas/pesan/file/audit, filter agen/project/waktu, hasil mengelompok |
| Laporan harian | Ringkasan Kapten + per agen, sama dengan cermin Telegram |
| Pengaturan | Perangkat/sesi/passkey, cabut sesi, notifikasi push per perangkat, jaga hangat per agen + biaya + rem 40/hari, kill switch konfirmasi dua langkah |

## 4. Perilaku live dan presence

- SSE terhubung: pesan, delivery, presence, papan, persetujuan berubah
  tanpa refresh. Indikator koneksi terlihat; putus → tanda "basi sejak
  HH:MM:SS" dan sambung ulang otomatis dengan kursor terakhir.
- `resync.required`: layar mengambil snapshot dan menandai "dimuat ulang",
  tidak diam-diam melompat.
- Presence: `listening` = checker menunggu di hub_wait; `working` =
  delivery ter-lease/ack belum dibalas; `idle` = checker hidup tidak
  menunggu; `offline` = heartbeat lewat 90 detik. Tooltip/ketuk kartu
  menjelaskan arti label dengan kata biasa.
- Agen tidur yang disebut: kartu menampilkan antre lalu working saat lease;
  teks bantuan jujur: "agen tidur bisa belasan menit bangun; deteksi pesan
  seketika, bangun sesi di luar kendali layar ini."

## 5. Keadaan UI wajib

Memuat, kosong (belum ada pesan/tugas), basi sinkron laptop, offline PWA
(ringkasan terakhir saja, tanpa isi pesan penuh, dibersihkan saat logout/
sesi dicabut), gagal login, sesi kedaluwarsa, sesi TOTP terbatas meminta
passkey step-up untuk tindakan berisiko, persetujuan kedaluwarsa, agen
pause/kill switch, checker offline, hub tidak terjangkau. Tiap keadaan
punya tindakan berikutnya yang jelas.

## 6. Aksesibilitas dan keamanan tampilan

Kontras cukup, fokus keyboard terlihat, label status teks, hormati gerak
dikurangi, isi pesan dirender teks aman (markdown/tautan tidak dieksekusi),
pratinjau file tanpa HTML/SVG aktif, notifikasi push hanya ringkasan tanpa
isi pesan, hash tindakan dan kedaluwarsa tampil di persetujuan.

## 7. Bahan untuk R.A.S.Y.A (sesudah rencana disetujui)

Kebutuhan layar di atas, urutan prioritas panel thread + kartu presence,
tata letak HP/desktop, keadaan UI Bab 5, dan batas jujur Bab 4. Gaya
visual, token warna, tipografi, dan Stitch prompt pack adalah pekerjaan
R.A.S.Y.A berikutnya, bukan dokumen ini.

## 8. Penutupan R.A.V.E.N. Tugas 10 di layar (Tugas 13)

- Panel thread maks 50 pesan per halaman kursor; markdown dan tautan tidak
  dieksekusi, ditampilkan teks aman — diuji di gerbang V2.3 (kecil 4).
- Layar login subdomain v2 menyatakan bootstrap passkey v2 bila belum
  terdaftar di subdomain ini; sesi subdomain lama tidak dianggap login v2
  (S3). Pengaturan menampilkan subdomain aktif dan status pintu login lama
  selama masa migrasi.
- Presence dan replay hanya untuk sesi Indra; sesudah sesi dicabut layar
  tidak memutar ulang kejadian dan meminta login lagi (S5).
- Kartu agen menampilkan jalur `poll/shadow/wait` dan versi checker dari
  heartbeat, supaya mode dan binary lama terlihat Kapten (S2, S4).
