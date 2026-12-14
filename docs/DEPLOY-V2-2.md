# Syarat Deploy V2.2 AgentOps

Dokumen ini mencatat persyaratan deploy resmi untuk AgentOps V2.2 sesuai mandat PRD dan SRS.

## 1. Subdomain dan Autentikasi Passkey
- **Subdomain v2**: Harus diakses melalui subdomain dedicated v2 (misalnya `agentops-v2.alfva.my.id`).
- **RP ID / Origin**: RP ID dan origin WebAuthn disesuaikan dengan domain v2 yang baru (`agentops-v2.alfva.my.id`).
- **Bootstrap Ulang Passkey**: Karena perubahan RP ID dan domain, passkey WebAuthn P-256 harus di-bootstrap ulang untuk Kapten (Indra) sebelum login pertama di v2.
- **TOTP Cadangan**: TOTP cadangan tersedia terbatas; token/sesi yang dihasilkan dari TOTP terbatas memiliki cakupan terbatas dan **ditolak** untuk aksi berisiko (cabut sesi, ubah sakelar path-mode agen, pause/kill, rotasi token).

## 2. Keamanan Cookie
- **Host-Only & HttpOnly**: Cookie sesi (`agentops_v2_session`) wajib diset dengan atribut `HttpOnly`, `Secure` (di production TLS), dan `SameSite=Lax`, serta bersifat **host-only** (tanpa domain scope agar tidak bocor ke subdomain lain).

## 3. Pensiun Sistem Lama
- **Masa Transisi**: Sistem login dan endpoint v1 dibiarkan berdampingan selama masa migrasi bertahap (shadow → wait).
- **Batas Waktu**: Login lama dan jalur poll murni wajib dimatikan selambat-lambatnya **14 hari** sesudah rollout penuh 12 agen di V2.2 dikonfirmasi stabil oleh Kapten.

## 4. Konfigurasi Proxy Stream (SSE)
- **Timeout Proxy**: Jalur SSE stream (`/api/v2/web/events/stream`) dan `hub_wait` memerlukan keep-alive yang panjang. Proxy (Nginx/Envoy/Cloudflare) wajib dikonfigurasi dengan timeout minimal **120 detik**:
  ```nginx
  proxy_read_timeout 120s;
  proxy_send_timeout 120s;
  proxy_buffering off;
  chunked_transfer_encoding on;
  ```
- **Heartbeat**: Hub mengirimkan SSE heartbeat setiap 15 detik untuk menjaga koneksi tetap hidup melewati firewall/proxy idle timeout.
