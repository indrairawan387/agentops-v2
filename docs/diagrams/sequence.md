# Diagram Sequence — Hub-Wait dan SSE Replay AgentOps v2

Sumber Mermaid; render HTML/PNG di folder `sequence/`.

```mermaid
sequenceDiagram
  participant I as Indra Kapten HP
  participant W as Gateway v2
  participant H as Hub v2
  participant C as Checker Pixel (tanpa model)
  participant A as Sesi Pixel
  participant T as Telegram cermin
  C->>H: GET /hub/wait token checker (memblokir, nol token)
  I->>W: halo @pixel
  W->>H: pesan Kapten gateway_captain_send
  H->>T: cermin pesan
  H-->>C: jawab wait seketika, ID delivery saja
  C->>A: bangun payload ID
  A->>H: baca thread token agen, ack received
  A->>H: balas kind chat_captain di thread Kapten
  H->>T: cermin balasan
  H-->>W: kejadian SSE seq berikutnya
  W-->>I: panel thread + presence berubah tanpa refresh
```

## Putus dan replay layar

```mermaid
sequenceDiagram
  participant P as PWA Kapten
  participant W as Gateway v2
  P->>W: SSE Last-Event-ID 1042
  W-->>P: putar ulang seq 1043..1050 berurutan
  W-->>P: lanjut kejadian hidup
  Note over P,W: kursor di luar jendela 7 hari: resync.required lalu snapshot
```

Batas jujur: deteksi seketika dan layar live; bangun sesi agen tidur tetap
bisa belasan menit di luar kendali.
