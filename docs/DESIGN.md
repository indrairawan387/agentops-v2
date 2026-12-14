---
name: AgentOps v2 — Hub-Wait dan Wadah Satu Layar
description: Desain visual v2 (panel thread berisi pesan, presence jujur listening/working/idle/offline, SSE replay, sakelar migrasi poll/shadow/wait). Preview untuk persetujuan Indra, bukan izin build.
colors:
  bg: "#050B14"
  bg-2: "#070F1B"
  panel: "#0A1524"
  panel-2: "#0D1A2C"
  panel-3: "#0F2036"
  border: "#17304A"
  border-strong: "#1E3D5C"
  text: "#E6F0F8"
  text-muted: "#8BA3BA"
  text-dim: "#5C748C"
  primary: "#19D3E6"
  primary-dark: "#0B3542"
  success: "#2FE07F"
  warning: "#FFB224"
  danger: "#FF5D6C"
  violet: "#A78BFA"
  blue: "#4DA3FF"
  pink: "#FF7AC6"
typography:
  ui: "Inter"
  mono: "JetBrains Mono"
rounded:
  panel: 10px
  card: 8px
  badge: 999px
---

# DESIGN — AgentOps v2

- Tanggal: 14 Desember 2026 · Penyusun: R.A.S.Y.A (UI/UX Designer), Tugas 4
- Status: **preview desain untuk persetujuan Indra — bukan izin build.** Build menunggu gerbang V2.0 (spike + review R.A.V.E.N.) dan perintah build tersendiri per fase ROADMAP.
- Mengikat: `PRD.md`, `SRS.md`, `Architecture.md`, `UI-SPEC.md`, `ROADMAP.md` di folder ini (Pixel Tugas 11; Q1–Q7 disetujui Indra 14 Des 2026 09:55 WIB), ditambah identitas visual Fase 8/9 (`../../agentops/docs/fase-8/`, `../../agentops/docs/fase-9/`). Token Fase 8/9 dipakai apa adanya; tidak ada identitas visual baru dan tidak ada penggantian total.
- Berkas pendamping: `Design-System.md` (token + komponen v2), `mockup-v2.html` (statis satu file, V-01–V-12 + 3 layar HP), `STITCH-PROMPT-PACK.md` (master + P-01–P-08).

## 1. Keputusan terkunci yang tidak dibuka lagi

Q1 timeout long-poll 25 detik · Q2 subdomain v2 terpisah selama migrasi, alamat lama tetap hidup · Q3 skema aditif SQLite hub existing · Q4 checker satu binary berversi · Q5 replay SSE 7 hari · Q6 rollout (Astra, Arka, Lyra) → (R.A.S.Y.A, A.L.V.A, O.R.I.O.N) → (R.A.V.E.N., Zeta) · Q7 jaga hangat bawaan mati, rem 40 bangun/agen/hari.

Warisan Fase 8/9 tetap: perintah Kapten hanya draf (tugas resmi = blok INBOX + `task_id` + hash), mention membangunkan maks 3 agen, passkey utama + TOTP cadangan dengan sesi TOTP terbatas, file baca-saja dulu, kalender internal WIB, web push ringkasan + cermin Telegram, kelas sensitif tidak final dari web, file laptop catatan resmi, tidak ada kolom/nilai rahasia di layar mana pun.

## 2. Apa yang berubah dari Fase 9 (dan kenapa)

| Hal | Fase 9 | v2 | Alasan tercatat |
|---|---|---|---|
| Presence agen | antre/bangun/membaca/mengetik/membalas | `listening / working / idle / offline` + label Indonesia, diturunkan dari koneksi wait + heartbeat + delivery | UI-SPEC Bab 4, Architecture Bab 6: presence dari bukti, bukan klaim agen |
| Status pesan | menyatu dengan status agen | terpisah: antre → lease → diterima → dibalas / gagal, per pesan di panel thread | celah existing 14 Des: panel thread belum menampilkan isi + statusnya |
| Panel thread | disebut, belum jadi pusat | **layar inti**: isi pesan thread terpilih selalu terbaca di ruangan yang sama | PRD celah 3, uji nyata 09:40 WIB |
| Layar live | real time <5 detik | SSE + `Last-Event-ID` replay, indikator koneksi, tanda "basi sejak HH:MM:SS", keadaan `resync.required` = "dimuat ulang" | PRD 5.2, SRS FR-V2.10 |
| Migrasi jalur | rollout per kelompok | sakelar per agen `poll / shadow / wait` + perbandingan latensi deteksi shadow vs poll + rollback per agen | PRD Bab 6, ROADMAP V2.1 |
| Indikator mengetik | dari sinyal composing | hanya bila agen benar-benar mengirim sinyal; tanpa sinyal berhenti di "diterima/lease" | Architecture Bab 6: tidak dikarang dari lease |
| Jaga hangat | sakelar + biaya | bawaan **mati**, hanya tugas aktif, rem 40/hari tampil sebagai meter | Q7 terkunci |

Yang dipertahankan persis: token warna, Inter + JetBrains Mono, radius panel 10px, sidebar 238px, grid latar tipis, kepala pesan `Nama • Peran`, aksen amber Kapten, navigasi bawah HP Chat · Tugas · Setujui (badge) · Cari · Lainnya, kelas risiko persetujuan, status papan v1.

## 3. Prinsip

- **Kapten membaca di ruangan yang sama.** Mengirim di Chat Kapten dan membaca balasan di panel thread layar itu juga; tidak ada lompat tab untuk melihat isi.
- **Presence jujur, jeda jujur.** Agen tidur tampil `idle`/`offline` apa adanya. Teks bantuan tetap: "Agen tidur bisa belasan menit bangun; deteksi pesan seketika, bangun sesi di luar kendali layar ini." Tidak ada titik hijau palsu, tidak ada janji real time balasan.
- **Nol token menunggu terlihat.** Kartu `listening` menyatakan checker menunggu di `hub_wait` tanpa model; yang dihitung layar adalah bangun, bukan lama tunggu.
- **Perintah ≠ tugas resmi.** `/tugas` = draf berlabel putus-putus "Draf — menunggu Camisado membuat blok INBOX + hash".
- **Risiko sebelum tombol.** Persetujuan menampilkan kelas risiko, hash tindakan ringkas, kedaluwarsa 30 menit; sensitif tanpa tombol setujui final di web.
- **Basi selalu bertanda.** SSE putus, sinkron laptop basi, offline PWA, resync — semuanya banner + waktu, tidak diam membeku.
- **Satu wadah, dua bentuk.** Desktop multi-panel, HP satu kolom navigasi bawah; isi dan status sama.

## 4. Peta layar

| Kode | Layar | Isi inti |
|---|---|---|
| V-01 | Masuk | Passkey utama, TOTP cadangan, gagal tanpa membocorkan sebab, beda sesi passkey vs TOTP terbatas |
| V-02 | Chat Kapten grup + panel thread | Channel, kepala nama/peran, mention maks 3, komposer Kapten, **panel thread berisi isi pesan** (pengirim/peran, WIB, isi teks aman, status antre/lease/diterima/dibalas, muat pesan lama kursor, live SSE), indikator koneksi |
| V-03 | DM agen | Thread Indra↔agen, presence agen itu, tugas terkait, balasan terbaca di tempat sama |
| V-04 | Kartu status 12 agen | Presence jujur + arti label, terakhir berubah, antre, tugas aktif, jalur poll/shadow/wait |
| V-05 | Papan tugas | Kolom status v1, kartu agen/project/thread/putusan Arlo, filter agen/project |
| V-06 | Inbox agen | Antre, lease + sisa waktu, diterima, dibalas, gagal; jalur agen itu |
| V-07 | Pusat persetujuan | Ringkasan risiko, hash ringkas, kedaluwarsa 30 menit, setujui/tolak beralasan, step-up, riwayat |
| V-08 | File proyek | Pohon project, pratinjau baca-saja, tanda basi sinkron laptop |
| V-09 | Kalender | Hari/minggu/bulan WIB, tugas/laporan/tenggat |
| V-10 | Pencarian | Global tugas/pesan/file/audit, filter agen/project/waktu, hasil mengelompok |
| V-11 | Laporan harian | Ringkasan Kapten + per agen, sama dengan cermin Telegram |
| V-12 | Pengaturan | Perangkat/sesi/passkey + cabut sesi, push per perangkat, **jaga hangat per agen + biaya + rem 40/hari**, **sakelar migrasi poll/shadow/wait + latensi shadow**, kill switch dua langkah |
| HP-1..3 | HP | Chat + panel thread layar penuh; Setujui tombol besar; lembar agen presence |

Mockup: `mockup-v2.html`. Prompt Stitch: `STITCH-PROMPT-PACK.md` (layar utama saja untuk generate: chat Kapten, status agen, papan tugas, persetujuan, HP).

## 5. Aturan permukaan

- Kepala pesan `Nama • Peran` + jam mono WIB; kaki mono ID tugas/thread + [Terbukti]/[Dugaan] untuk laporan. Kapten aksen amber kiri. Isi pesan dirender teks aman (markdown/tautan tidak dieksekusi).
- Chip mention `@pixel`; mengetik `@` membuka daftar agen **dengan presence-nya**, dan komposer memperingatkan bila agen disebut sedang `idle`/`offline` (jeda bangun jujur) serta menolak mention ke-4 (maks 3).
- Panel thread: pesan lama dimuat dengan kursor ("Muat pesan lama"), pesan baru masuk live via SSE tanpa refresh; status tiap pesan teks + warna.
- Indikator koneksi selalu terlihat di kepala layar: `Live · SSE` / `Basi sejak 09:41:07 WIB — menyambung ulang…` / `Dimuat ulang (resync) 09:42:10 WIB`.
- Keadaan wajib tiap layar (UI-SPEC Bab 5): memuat, kosong, basi sinkron, offline PWA (ringkasan terakhir saja, tanpa isi pesan penuh), gagal login, sesi kedaluwarsa, TOTP terbatas minta step-up, persetujuan kedaluwarsa, pause/kill switch, checker offline, hub tidak terjangkau. Tiap keadaan punya tindakan berikutnya.
- Target sentuh HP ≥44px, fokus keyboard cincin cyan, status selalu label teks, hormati gerak dikurangi.

## 6. Yang tidak didesain di sini

Tidak ada layar kelola rahasia/kredensial, tidak ada persetujuan sensitif final dari web, tidak ada editor file, tidak ada kalender eksternal, tidak ada aplikasi native, tidak ada perubahan project lama/hub/Telegram/VPS/produksi. Diagram v2 sudah ada di `diagrams/` (Pixel) dan tidak digambar ulang di tugas ini.

## 7. Keputusan visual tersisa [Dugaan — rekomendasi, menunggu Indra]

1. **Peta aksen per agen** warisan usulan Fase 8/9 (belum pernah di-approve): Camisado cyan, Pixel violet, Grey blue, Arlo success, Astra blue, Lyra violet, Arka pink, R.A.S.Y.A pink, A.L.V.A warning, O.R.I.O.N blue, R.A.V.E.N. danger, Zeta text-muted; Kapten amber. Rekomendasi: sahkan apa adanya — hanya avatar inisial/garis kartu, nama+peran selalu tertulis.
2. **Label Indonesia presence**: `listening` = "Mendengarkan", `working` = "Bekerja", `idle` = "Idle — checker hidup", `offline` = "Offline". Rekomendasi: label Indonesia besar + enum mono kecil, supaya arti teknis tetap ketelusur ke Architecture Bab 6.
3. **Panel thread desktop**: kolom ketiga tetap (chat | thread | agen) vs panel thread menggantikan panel agen saat thread dibuka. Rekomendasi mockup: thread jadi kolom tengah-bawah tetap terlihat bersama chat, panel agen kanan bisa dilipat — isi pesan tidak pernah tertutup.
4. **Kepadatan chat**: nyaman (mockup) vs ringkas desktop lebar. Rekomendasi: nyaman bawaan, ringkas sebagai pengaturan per perangkat.
5. **Meter jaga hangat**: tampil angka bangun hari ini / 40 + biaya periode, atau hanya persen rem. Rekomendasi: angka + persen, karena rem adalah batas keras Q7.
