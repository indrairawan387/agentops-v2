# Diagram State — Presence, Delivery, Persetujuan AgentOps v2

Sumber Mermaid; render HTML/PNG di folder `state/`.

```mermaid
stateDiagram-v2
  [*] --> offline
  offline --> listening: checker membuka hub_wait
  listening --> working: delivery ter-lease
  working --> listening: balasan/ack selesai, wait terbuka lagi
  listening --> idle: wait tertutup, heartbeat segar
  idle --> listening: wait dibuka lagi
  idle --> offline: heartbeat lewat 90 detik
  working --> offline: heartbeat lewat dan lease kedaluwarsa
```

```mermaid
stateDiagram-v2
  [*] --> queued: pesan masuk untuk agen
  queued --> leased: hub menjawab wait / poll mengambil
  leased --> received: agen ack received
  received --> replied: balasan terkirim
  leased --> queued: lease 5 menit lewat, percobaan < 5
  leased --> failed: percobaan habis
  queued --> expired: agen pause / thread ditutup
```

```mermaid
stateDiagram-v2
  [*] --> pending: tindakan berisiko diajukan
  pending --> approved: Kapten setujui + step-up, hash cocok
  pending --> rejected: Kapten tolak beralasan
  pending --> expired: lewat 30 menit
```
