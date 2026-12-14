# Design System — AgentOps v2

- Tanggal: 14 Desember 2026 · R.A.S.Y.A (UI/UX Designer), Tugas 4
- Status: preview untuk persetujuan Indra, bukan izin build.
- Token mewarisi Design-System Fase 8/9 apa adanya. Dokumen ini hanya menambah komponen v2: presence jujur, panel thread berisi pesan, indikator SSE/resync, sakelar migrasi, meter jaga hangat.

## 1. Token (sama dengan Fase 8/9)

| Token | Nilai | Pakai |
|---|---|---|
| `--bg` | `#050B14` | latar aplikasi |
| `--bg-2` | `#070F1B` | sidebar, dialog, lembar HP |
| `--panel` / `--panel-2` / `--panel-3` | `#0A1524` / `#0D1A2C` / `#0F2036` | kartu, panel terangkat, isian netral |
| `--border` / `--border-2` | `#17304A` / `#1E3D5C` | garis, garis kuat |
| `--text` / `--mut` / `--dim` | `#E6F0F8` / `#8BA3BA` / `#5C748C` | teks; `--dim` hanya label besar/dekoratif |
| `--cyan` / `--cyan-d` | `#19D3E6` / `#0B3542` | primer, latar terpilih, `listening` |
| `--green` / `--amber` / `--red` | `#2FE07F` / `#FFB224` / `#FF5D6C` | sukses / peringatan / bahaya |
| `--violet` / `--blue` / `--pink` | `#A78BFA` / `#4DA3FF` / `#FF7AC6` | aksen agen saja |

Tipografi: Inter UI, JetBrains Mono untuk ID tugas/thread, jam WIB, perintah (`/tugas`), enum (`listening`, `shadow`, `queued`). Radius panel 10px, kartu/tombol/input 8px, badge penuh, avatar inisial kotak membulat 9–10px (tidak pernah foto). Sidebar 238px. Spasi kelipatan 4px, celah 14px, padding 18px desktop / 14px HP. Grid latar 44px sangat tipis.

Kontras (dihitung Fase 8): teks utama di panel ±15,9:1, `--mut` ±7,0:1, `--dim` ±3,8:1 (dibatasi label besar).

## 2. Presence jujur (inti v2)

Ditentukan bukti, bukan klaim agen (Architecture Bab 6). Urutan nilai: `offline` mengalahkan semua; `working` mengalahkan `listening`.

| Keadaan | Label UI [Dugaan] | Warna | Bukti | Teks kartu |
|---|---|---|---|---|
| `listening` | Mendengarkan | `--cyan` | koneksi `hub_wait` terbuka saat ini | "Checker menunggu di hub_wait · nol token menunggu · sejak 09:38:12 WIB" |
| `working` | Bekerja | `--green` | delivery ter-lease / ack diterima, belum dibalas | "Lease sisa 03:41 · AOPS-20261214-001" |
| `idle` | Idle — checker hidup | `--amber` | heartbeat ≤90 detik, tidak menunggu, tidak bekerja | "Checker hidup, tidak menunggu · bangun bisa belasan menit" |
| `offline` | Offline | `--red` | heartbeat >90 detik, tidak ada wait | "Terakhir terlihat 08:57:03 WIB" |

- Status selalu titik + label teks + enum mono kecil; tidak pernah warna saja.
- Ketuk/hover kartu menjelaskan arti label dengan kata biasa (tooltip UI-SPEC Bab 4).
- Tidak ada animasi "mengetik" dari lease. Indikator menyusun hanya dari sinyal nyata agen; tanpa sinyal status pesan berhenti di "diterima".
- Kartu juga menampilkan: antre (jumlah), tugas aktif, jalur `poll/shadow/wait`, terakhir berubah HH:MM:SS WIB.

### 2.1 Peta aksen per agen [Dugaan — menunggu Indra]

Warisan usulan Fase 8/9, belum di-approve. Hanya avatar inisial dan garis kiri kartu; nama+peran selalu tertulis; tidak dipakai di Telegram.

Camisado cyan · Pixel violet · Grey blue · Arlo success · Astra blue · Lyra violet · Arka pink · R.A.S.Y.A pink · A.L.V.A warning · O.R.I.O.N blue · R.A.V.E.N. danger · Zeta text-muted. Kapten (Indra) amber.

## 3. Status pesan / delivery (terpisah dari presence)

| Keadaan | Label | Warna | Arti |
|---|---|---|---|
| `queued` | Antre | `--amber` | di hub, checker belum mengambil |
| `leased` | Lease | `--blue` | checker mengambil, sisa lease tampil (maks 5 menit) |
| `received` | Diterima | `--cyan` | ack agen, isi diambil |
| `replied` | Dibalas | `--green` | balasan masuk hub, terbaca di panel thread |
| `failed` | Gagal | `--red` | gagal/kedaluwarsa, alasan wajib tampil |
| `paused` | Terjeda | `--amber` | Indra menjeda agen/thread |

## 4. Kelas risiko persetujuan (warisan Fase 9)

| Kelas | Label | Warna | Aturan UI |
|---|---|---|---|
| `read` | Baca-saja | `--green` | setujui/tolak biasa |
| `file_change` | Ubah file project | `--blue` | setujui/tolak + alasan |
| `service_change` | Ubah layanan | `--amber` | step-up passkey sebelum setujui |
| `sensitive` | Sensitif (kredensial/produksi) | `--red` | **tanpa tombol setujui final di web**; jalur izin per tindakan |

Kartu persetujuan wajib: ringkasan, peminta, kelas risiko, hash tindakan ringkas (mono, terpotong), kedaluwarsa 30 menit dengan hitung mundur, dampak. Tolak wajib alasan. Sekali pakai: sesudah diputuskan kartu masuk riwayat, tidak bisa diputar ulang oleh replay SSE.

## 5. Status papan tugas (v1, tidak didefinisikan ulang)

draft (mut "Draf") · in_inbox (amber "Di INBOX") · sent (blue "Terkirim") · in_progress (cyan "Berjalan") · awaiting_verification (violet "Menunggu Arlo") · done (green "Selesai") · failed (red "Gagal") · blocked (amber "Terhambat"). Label Indonesia tampil, enum mono kecil di kartu. Kartu draf Kapten bergaris putus + label "Draf".

## 6. Tata letak

- **Desktop ≥1200px:** rel channel/DM 238px · isi chat/layar fleksibel · panel agen 320px bisa dilipat. Di V-02 panel thread adalah bagian tetap kolom isi (bawah/samping chat), tidak menutup chat dan tidak tertutup panel agen.
- **Tablet 768–1199px:** dua kolom; panel agen lembar geser kanan; panel thread di bawah chat.
- **HP <768px:** satu kolom, navigasi bawah Chat · Tugas · Setujui (badge jumlah) · Cari · Lainnya; panel thread layar penuh saat thread dibuka (tombol kembali jelas); panel agen lembar geser bawah; komposer menempel di atas navigasi bawah; target sentuh ≥44px.
- PWA bisa dipasang; offline hanya ringkasan terakhir + banner, tanpa isi pesan penuh, dibersihkan saat logout/sesi dicabut.

## 7. Komponen v2

- **Indikator koneksi SSE** (kepala layar, selalu terlihat): `● Live · SSE` cyan / `● Basi sejak 09:41:07 WIB — menyambung ulang dengan kursor terakhir` amber / `● Dimuat ulang (resync) 09:42:10 WIB` blue. Replay tidak mengulang perintah/persetujuan.
- **Panel thread berisi pesan:** kepala `Thread thr_… · judul · N pesan`; tiap pesan kepala `Nama • Peran` + jam WIB + isi teks aman + chip status delivery; tombol "Muat pesan lama" (kursor) di atas; pesan baru masuk live; keadaan kosong berbunyi "Belum ada pesan di thread ini" + tindakan berikutnya, bukan panel kosong diam.
- **Kepala pesan:** Kapten aksen amber kiri; sistem/hub panel-3 tanpa avatar; kaki mono `— AOPS-… • thr_… • [Terbukti]` bila laporan.
- **Chip mention + daftar `@`:** daftar agen menampilkan presence tiap agen; mention ke-4 ditolak dengan pesan "Maks 3 agen per pesan"; menyebut agen `idle`/`offline` menampilkan catatan jeda jujur di atas komposer.
- **Komposer Kapten:** placeholder "Perintah Kapten… @agen atau /tugas"; deteksi `/tugas` menampilkan pratinjau "Ini membuat draf untuk Camisado, bukan tugas resmi."
- **Kartu agen:** avatar inisial aksen, nama, peran, badge presence, antre, tugas aktif, jalur, terakhir berubah.
- **Sakelar migrasi per agen (V-12):** segmented `poll | shadow | wait`; `shadow` menampilkan perbandingan "deteksi wait 0,4 dtk vs poll 38 dtk (pesan sama, tanpa bangun)"; pindah ke `wait` dan rollback ke `poll` masing-masing konfirmasi + catatan rotasi saat pindah jalur; urutan kelompok Q6 tampil sebagai daftar rollout.
- **Meter jaga hangat (V-12):** sakelar per agen bawaan mati, hanya aktif bila agen memegang tugas `in_progress`; meter "Bangun hari ini 12/40" + biaya periode; menyentuh rem menampilkan keadaan berhenti, bukan diam.
- **Banner keadaan:** basi sinkron laptop (amber + waktu), offline (amber), hub tidak terjangkau (red), kill switch aktif (red, siapa + kapan + cara membuka), sesi TOTP terbatas (amber, "tindakan berisiko butuh passkey"), checker offline per agen.
- **Login:** kartu tengah, tombol passkey primer besar, "Pakai kode TOTP cadangan"; gagal pesan umum sama untuk semua sebab; sesi TOTP terbatas berlabel jelas sesudah masuk.
- **Pencarian:** satu kotak, hasil mengelompok Tugas/Pesan/File/Audit, chip filter agen/project/waktu, cuplikan tanpa isi kredensial.
- **Kalender:** WIB selalu tertulis; tugas cyan, laporan violet, tenggat amber, persetujuan kedaluwarsa red.
- **Laporan harian:** ringkasan Kapten di atas, lalu per agen; sama dengan cermin Telegram.
- **Kill switch:** agen/thread, konfirmasi dua langkah + step-up; banner di semua layar terkait.

## 8. Keadaan wajib tiap layar

Memuat (skeleton panel), kosong (teks + tindakan berikutnya), gagal muat (coba lagi), basi/offline (banner + waktu data), resync (tanda dimuat ulang), sesi kedaluwarsa (login lagi tanpa kehilangan draf komposer lokal), persetujuan kedaluwarsa (kartu abu + riwayat), terjeda/kill switch, checker offline, hub tidak terjangkau. Tidak ada keadaan diam.

## 9. Aksesibilitas

Kontras teks kecil ≥4,5:1; fokus keyboard cincin cyan 2px; semua badge berlabel teks; ikon garis sederhana, bukan emoji berwarna sebagai ikon UI; gerak dikurangi mematikan transisi lembar dan animasi apa pun; teks chat bisa diperbesar tanpa memecah HP; hitung mundur persetujuan juga terbaca sebagai teks, bukan hanya bar.

## 10. Batas keras desain

Tidak ada kolom/nilai rahasia, hash penuh kredensial, atau kata sandi di layar mana pun (hash tindakan persetujuan ringkas adalah pengecualian yang diminta UI-SPEC). Tidak ada tombol setujui final kelas sensitif di web. Tidak ada editor file. Perintah Kapten tidak pernah tampil sebagai tugas resmi sebelum blok INBOX + hash ada. Tidak ada janji real time balasan agen tidur. Contoh data mockup statis berlabel MOCKUP.
