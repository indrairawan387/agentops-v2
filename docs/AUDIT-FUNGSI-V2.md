# AUDIT-FUNGSI-V2 — Matriks audit semua fungsi AgentOps v2 terhadap dokumen

- Tanggal: 2026-12-14 (Tugas 31 Verifier, atas perintah Indra)
- Basis: repo agentops-v2 main 6a15808, live https://agentops-v2.alfva.my.id/
- Dokumen acuan: PRD.md (Bab 5.1-5.9), SRS, UI-SPEC, ROADMAP (V2.0-V2.6), DESIGN, Design-System, mockup-v2.html, STITCH-PROMPT-PACK
- Metode: [Terbukti] baca kode/endpoint/UI, tes -race dan vet dijalankan Verifier pada gerbang Tugas 20-30, cek live UI 200 dan presence tanpa sesi 401, bukti screenshot Indra, bukti nyata chat Kapten halo @arlo dua arah 18.36 dan 20.20 WIB. Audit baca saja, kode tidak diperbaiki.
- Status: JALAN = terbukti kode+tes/live; SEBAGIAN = ada tapi belum lengkap; MOCK = tampilan ada tanpa fungsi nyata; BELUM FASE = memang jadwal fase berikutnya menurut ROADMAP.

## Matriks

| Fungsi (dokumen) | Status | Bukti | Parah | Perbaikan / pemilik / fase |
|---|---|---|---|---|
| hub_wait long-poll (PRD 5.1, V2.1) | JALAN | Tes -race hijau Tugas 20/21, checker Arlo bangun <1 dtk Tugas 22, halo @arlo terbaca | - | Rollout 8 agen sisa di V2.6 |
| Checker scope ID saja, shadow, rollback poll (V2.1) | JALAN | Tes Tugas 21, shadow Pixel, rollback per agen diaudit | - | Manifest bertanda tangan sebelum sebar binary luas |
| Login passkey WebAuthn (V2.2) | JALAN | Register+login nyata Indra sesudah perbaikan signature Tugas 26, tes CBOR browser | - | Bootstrap env acak wajib, fallback hardcoded jangan hidup |
| Login TOTP terbatas (V2.2) | JALAN | Vektor RFC hijau, sesi terbatas ditolak aksi berisiko Tugas 23/24 | - | Uji nyata TOTP Indra belum tercatat |
| Sesi cookie Secure host-only, CSRF, cabut sesi (V2.2) | JALAN | Cookie host-only HttpOnly SameSite Lax Secure TLS, CSRF salah 403 Tugas 28, cabut sesi memutus SSE Tugas 23 | - | - |
| SSE replay Last-Event-ID (PRD 5.2, V2.2) | JALAN | Replay tepat sekali header/query Tugas 30, event message.created tampil, heartbeat 15 dtk | Sedang | Latensi bangun checker pernah 75 dtk, pantau |
| Presence jujur 12 agen (PRD 5.3, V2.2) | SEBAGIAN | Judul UI 12 Agen tetapi hanya 4 inti terdaftar token (Arlo, Camisado, Grey, Pixel) sesuai screenshot Indra; 8 agen lain belum ada di hub | Tinggi | Daftarkan 12 agen atau label jujur 4 pilot; pemilik Lyra/Grey, V2.6 rollout, label bisa segera |
| Chat Kapten kirim + mention maks 3 (PRD 5.4, V2.3) | JALAN | Sesi cookie kirim Tugas 28, halo @arlo dua arah nyata | - | - |
| Panel thread isi 50/halaman escape (PRD 5.4) | JALAN | Tes Tugas 23, pesan tampil di screenshot Indra | - | - |
| Chat grup channel + DM per agen (PRD 5.4, V2.3) | SEBAGIAN | UI ada label Channel, thread kapten jalan; DM/channel terpisah belum terbukti endpoint/UI khusus | Tinggi | Grey, V2.3 |
| Perintah Kapten /tugas + draf tugas (PRD 5.5, V2.3) | SEBAGIAN | Placeholder komposer menyebut /tugas; endpoint draf v2 belum ada di daftar endpoint | Tinggi | Grey, V2.3 |
| Papan tugas (PRD 5.6, V2.4) | BELUM FASE | Tidak ada endpoint papan; jadwal V2.4 | Sedang | Grey, V2.4 |
| Inbox agen di UI (PRD 5.6, V2.4) | BELUM FASE | Inbox hub API ada untuk agen, UI inbox Kapten belum | Sedang | Grey, V2.4 |
| Pusat persetujuan (PRD 5.6, V2.4) | MOCK | UI menampilkan Persetujuan menunggu 0 tanpa endpoint persetujuan; angka nol bukan bukti kosong nyata | Tinggi | Sembunyikan/label belum fase sampai V2.4, Grey |
| File baca-saja (PRD 5.7, V2.5) | BELUM FASE | Tidak ada endpoint file | Rendah | V2.5 |
| Kalender (PRD 5.7, V2.5) | BELUM FASE | Tidak ada endpoint kalender | Rendah | V2.5 |
| Pencarian (PRD 5.7, V2.5) | BELUM FASE | Tidak ada endpoint pencarian v2 | Rendah | V2.5 |
| Laporan harian (PRD 5.7, V2.5) | BELUM FASE | Tidak ada endpoint laporan | Rendah | V2.5 |
| Pengaturan (UI-SPEC) | SEBAGIAN | Path-mode/pause admin ada di API, UI pengaturan belum | Sedang | Grey, V2.4/V2.6 |
| Audit log hub (SRS) | JALAN | Endpoint audit hub ada, rantai hash teruji sejak v1/S1-S4 | - | Tampilkan di UI V2.4 |
| Jaga hangat terbatas (PRD 5.8, V2.6) | BELUM FASE | Belum ada | Rendah | V2.6 |
| Rollout 12 bertahap (PRD 5.9, V2.6) | SEBAGIAN | 4 inti wait aktif, 8 belum | Tinggi | Lyra/Grey per kelompok, V2.6 |
| Mockup Stitch vs UI nyata (DESIGN/UI-SPEC) | SEBAGIAN | UI satu layar jalan tetapi jauh lebih sederhana dari mockup; label channel/persetujuan mendahului fungsi | Sedang | Samakan label dengan fungsi nyata tiap fase |

## Urutan parah
1. Tinggi: presence berlabel 12 padahal 4 terdaftar; persetujuan mock menunggu 0; DM/channel dan /tugas draf belum nyata padahal UI menyiratkan ada; rollout 8 agen belum.
2. Sedang: papan/inbox UI belum (V2.4), pengaturan UI belum, latensi bangun tidak selalu <1 dtk, UI vs mockup.
3. Rendah: file/kalender/pencarian/laporan/jaga hangat memang V2.5/V2.6.

## Kesimpulan
[Terbukti] Inti V2.0-V2.2 dan kirim Kapten V2.3 awal jalan nyata. [Terbukti] Ketidaksesuaian utama bukan inti rusak, melainkan label UI mendahului fungsi (12 agen, persetujuan, channel) dan fungsi V2.3 akhir-V2.6 belum dibangun. Rekomendasi: betulkan label jujur segera, selesaikan V2.3 DM/draf, lalu V2.4 papan/inbox/persetujuan nyata.
