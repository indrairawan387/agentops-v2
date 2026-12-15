# Retensi V2.6 — cakupan

Terkunci PRD/SRS, ditegakkan hub saat start dan berkala tiap 6 jam
(`StartRetentionLoop`, Tugas 70):

- Pesan hub: 90 hari, lalu dipangkas.
- Event SSE (replay): 7 hari, lalu dipangkas.
- Audit: 1 tahun. Pemangkasan mengganti awalan lama dengan satu event
  jangkar `audit.retention_anchor` (jumlah terpangkas + hash terakhir
  terpangkas) dan merantai ulang sisanya, sehingga ekspor audit tetap
  lolos verifikasi rantai hash dan pemangkasannya sendiri teraudit.

Di luar cakupan retensi hub (tanggung jawab operator/Lyra):
- Cadangan hasil ekspor backup web: file di tangan operator, rotasi dan
  hapus manual sesuai kebijakan yang sama (90 hari/1 tahun).
- Salinan sync/gateway di laptop dan mirror Telegram: retensi mengikuti
  penyimpanan masing-masing; hub tidak bisa menghapus salinan luar.
- Sync antar-hub/gateway hanya lewat HTTPS di lapisan deploy (Caddy/TLS),
  bukan di kode hub.
