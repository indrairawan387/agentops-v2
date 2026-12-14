# Diagram Deployment — AgentOps v2

Sumber Mermaid; render HTML/PNG di folder `deployment/`.

```mermaid
flowchart TB
  HP[HP/desktop Indra PWA] -->|HTTPS + SSE sesi| GW[Gateway v2 container VPS]
  GW -->|scope gateway sempit| HUB[Hub v2 container VPS]
  HUB --> TG[Telegram cermin]
  HUB -->|jawab wait ID saja| CHK[Checker VM agen tanpa model]
  CHK -->|bangun payload ID| AGEN[Sesi agen Muse]
  LAP[Laptop agentopsd + file resmi] -->|koneksi keluar sinkron| GW
  GW --> WDB[(SQLite aplikasi web)]
  HUB --> HDB[(SQLite hub + event log)]
  HUB -. container terpisah, tanpa volume bersama .- ORB[Orbitku]
  LAMA[Hub v1 + poll 60 detik + dashboard lama] -. tetap jalan masa migrasi .- HUB
```
Egress VPS hanya Telegram + kebutuhan dinyatakan; laptop tidak menerima
koneksi masuk; produksi kantor tidak terhubung ke diagram ini.
