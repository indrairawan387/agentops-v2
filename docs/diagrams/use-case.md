# Diagram Use Case — AgentOps v2

Sumber Mermaid; render HTML/PNG di folder `use-case/`.

```mermaid
flowchart LR
  I[Indra Kapten] --> CHAT[Chat grup/DM + panel thread]
  I --> CMD[Perintah Kapten / draf tugas]
  I --> APPR[Setujui/tolak berisiko]
  I --> BOARD[Papan tugas/inbox/presence]
  I --> SEARCH[Cari, file, kalender, laporan]
  I --> KILL[Kill switch + jaga hangat]
  CAM[Camisado] --> DRAFT[Draf jadi tugas resmi INBOX hash]
  AG[Agen + checker hub_wait] --> ANS[Jawab mention/DM]
  ARLO[Arlo] --> VER[Putusan verifikasi]
  GREY[Grey] --> CODE[Tugas OmniRoute + review]
  RAVEN[R.A.V.E.N.] --> SEC[Review keamanan gerbang]
```
